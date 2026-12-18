package analytics

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The query language: a source, filters, free words, then optional pipe
// stages.
//
//	from:events kind:death floor:"Cave 1" | count by player
//	from:players kills>10 | sort kills desc | limit 5
//	from:packets dir:C cmd:60 sub:0A player:Pix
//	monomate                                  (words match the text field)
//
// Filters are field, operator, value. Operators:
//
//	:   equals (case-insensitive); a comma-separated value matches any of them
//	!:  does not equal
//	~   contains
//	>  <  >=  <=   numbers, and times/dates compared as text ("day>=2026-12-12")
//
// Pipe stages: "count by f[,g]", "sum f by g", "avg f by g", "sort f [asc|desc]",
// "limit n", "fields f,g,…".

// Field describes one column of a source.
type Field struct {
	Name string `json:"name"`
	Doc  string `json:"doc"`
}

// Source is something to query: its columns, and every row.
type Source struct {
	Name   string
	Doc    string
	Fields []Field
	Each   func(yield func(Row) bool) // newest first
}

// Row is one record: column name to value (string, int or float64).
type Row map[string]any

// Query is a parsed query.
type Query struct {
	From    string   `json:"from"`
	Filters []Filter `json:"filters"`
	Words   []string `json:"words"`
	Stages  []Stage  `json:"stages"`
}

// Filter is one field condition.
type Filter struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// Stage is one pipe stage.
type Stage struct {
	Kind  string   `json:"kind"`  // count, sum, avg, sort, limit, fields
	Field string   `json:"field"` // sum/avg/sort
	By    []string `json:"by"`    // count/sum/avg group keys; fields list
	Desc  bool     `json:"desc"`
	N     int      `json:"n"`
}

// Result is what a query returns.
type Result struct {
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
	Matched int      `json:"matched"` // rows that passed the filters
	Scanned int      `json:"scanned"`
	Capped  bool     `json:"capped"` // the scan stopped at MaxScan
	Note    string   `json:"note,omitempty"`
}

const (
	MaxRows = 500     // rows returned
	MaxScan = 2000000 // rows looked at
)

// Parse reads a query.
func Parse(s string) (Query, error) {
	parts := splitPipes(s)
	q := Query{From: "events"}
	toks, err := tokens(parts[0])
	if err != nil {
		return q, err
	}
	for _, t := range toks {
		if f, ok := splitFilter(t); ok {
			if f.Field == "from" {
				q.From = strings.ToLower(f.Value)
				continue
			}
			q.Filters = append(q.Filters, f)
			continue
		}
		q.Words = append(q.Words, strings.ToLower(t))
	}
	for _, p := range parts[1:] {
		st, err := parseStage(p)
		if err != nil {
			return q, err
		}
		q.Stages = append(q.Stages, st)
	}
	return q, nil
}

func splitPipes(s string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	for _, r := range s {
		switch {
		case r == '"':
			quoted = !quoted
			cur.WriteRune(r)
		case r == '|' && !quoted:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	return append(out, cur.String())
}

// tokens splits on spaces, keeping quoted runs ("Cave 1") together and
// dropping the quotes.
func tokens(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	quoted, any := false, false
	flush := func() {
		if any {
			out = append(out, cur.String())
		}
		cur.Reset()
		any = false
	}
	for _, r := range s {
		switch {
		case r == '"':
			quoted, any = !quoted, true
		case unicode.IsSpace(r) && !quoted:
			flush()
		default:
			cur.WriteRune(r)
			any = true
		}
	}
	if quoted {
		return nil, fmt.Errorf("unclosed quote")
	}
	flush()
	return out, nil
}

var ops = []string{">=", "<=", "!:", ":", "~", ">", "<"}

func splitFilter(t string) (Filter, bool) {
	best, at := "", -1
	for _, op := range ops {
		if i := strings.Index(t, op); i > 0 && (at < 0 || i < at || i == at && len(op) > len(best)) {
			best, at = op, i
		}
	}
	if at <= 0 {
		return Filter{}, false
	}
	name := strings.ToLower(t[:at])
	for _, r := range name {
		if !(r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return Filter{}, false
		}
	}
	return Filter{Field: name, Op: best, Value: t[at+len(best):]}, true
}

func parseStage(p string) (Stage, error) {
	f, err := tokens(p)
	if err != nil {
		return Stage{}, err
	}
	if len(f) == 0 {
		return Stage{}, fmt.Errorf("empty pipe stage")
	}
	kind := strings.ToLower(f[0])
	list := func(s string) []string {
		var out []string
		for _, x := range strings.Split(strings.ToLower(s), ",") {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
		return out
	}
	switch kind {
	case "count":
		if len(f) == 1 {
			return Stage{Kind: "count"}, nil
		}
		if len(f) == 3 && strings.EqualFold(f[1], "by") {
			return Stage{Kind: "count", By: list(f[2])}, nil
		}
	case "sum", "avg", "max", "min":
		if len(f) == 2 {
			return Stage{Kind: kind, Field: strings.ToLower(f[1])}, nil
		}
		if len(f) == 4 && strings.EqualFold(f[2], "by") {
			return Stage{Kind: kind, Field: strings.ToLower(f[1]), By: list(f[3])}, nil
		}
	case "sort":
		if len(f) == 2 || len(f) == 3 {
			st := Stage{Kind: "sort", Field: strings.ToLower(f[1])}
			if len(f) == 3 {
				switch strings.ToLower(f[2]) {
				case "desc":
					st.Desc = true
				case "asc":
				default:
					return Stage{}, fmt.Errorf("sort %s: asc or desc", f[2])
				}
			}
			return st, nil
		}
	case "limit", "head":
		if len(f) == 2 {
			n, err := strconv.Atoi(f[1])
			if err != nil || n < 1 {
				return Stage{}, fmt.Errorf("limit needs a positive number")
			}
			return Stage{Kind: "limit", N: n}, nil
		}
	case "fields":
		if len(f) == 2 {
			return Stage{Kind: "fields", By: list(f[1])}, nil
		}
	default:
		return Stage{}, fmt.Errorf("unknown stage %q: count, sum, avg, min, max, sort, limit or fields", f[0])
	}
	return Stage{}, fmt.Errorf("can't read %q", strings.TrimSpace(p))
}

// String writes the query back in its canonical form.
func (q Query) String() string {
	var b strings.Builder
	b.WriteString("from:" + q.From)
	for _, f := range q.Filters {
		b.WriteString(" " + f.Field + f.Op + quote(f.Value))
	}
	for _, w := range q.Words {
		b.WriteString(" " + quote(w))
	}
	for _, s := range q.Stages {
		b.WriteString(" | ")
		switch s.Kind {
		case "count":
			b.WriteString("count")
			if len(s.By) > 0 {
				b.WriteString(" by " + strings.Join(s.By, ","))
			}
		case "sum", "avg", "min", "max":
			b.WriteString(s.Kind + " " + s.Field)
			if len(s.By) > 0 {
				b.WriteString(" by " + strings.Join(s.By, ","))
			}
		case "sort":
			b.WriteString("sort " + s.Field)
			if s.Desc {
				b.WriteString(" desc")
			}
		case "limit":
			b.WriteString("limit " + strconv.Itoa(s.N))
		case "fields":
			b.WriteString("fields " + strings.Join(s.By, ","))
		}
	}
	return b.String()
}

func quote(s string) string {
	if strings.ContainsAny(s, " \t|") {
		return `"` + s + `"`
	}
	return s
}

// Run runs q against the source it names.
func Run(q Query, sources map[string]*Source) (Result, error) {
	src := sources[q.From]
	if src == nil {
		names := make([]string, 0, len(sources))
		for n := range sources {
			names = append(names, n)
		}
		sort.Strings(names)
		return Result{}, fmt.Errorf("unknown source %q: try %s", q.From, strings.Join(names, ", "))
	}
	known := map[string]bool{}
	for _, f := range src.Fields {
		known[f.Name] = true
	}
	for _, f := range q.Filters {
		if !known[f.Field] {
			return Result{}, fmt.Errorf("%s has no field %q", src.Name, f.Field)
		}
	}
	for _, s := range q.Stages {
		for _, k := range append(append([]string{}, s.By...), s.Field) {
			if k != "" && !known[k] {
				return Result{}, fmt.Errorf("%s has no field %q", src.Name, k)
			}
		}
	}
	cols := make([]string, len(src.Fields))
	for i, f := range src.Fields {
		cols[i] = f.Name
	}
	var res Result
	var rows []Row
	grouped := false
	for _, s := range q.Stages {
		if s.Kind == "count" || s.Kind == "sum" || s.Kind == "avg" || s.Kind == "min" || s.Kind == "max" {
			grouped = true
		}
	}
	// Without grouping or sorting the first MaxRows matches are enough.
	needAll := grouped
	for _, s := range q.Stages {
		if s.Kind == "sort" {
			needAll = true
		}
	}
	src.Each(func(r Row) bool {
		res.Scanned++
		if res.Scanned > MaxScan {
			res.Capped = true
			return false
		}
		if !match(r, q) {
			return true
		}
		res.Matched++
		if needAll || len(rows) < MaxRows {
			rows = append(rows, r)
		}
		return true
	})
	for _, s := range q.Stages {
		switch s.Kind {
		case "count", "sum", "avg", "min", "max":
			cols, rows = group(rows, s)
		case "sort":
			sortRows(rows, s.Field, s.Desc)
		case "limit":
			if len(rows) > s.N {
				rows = rows[:s.N]
			}
		case "fields":
			cols = s.By
		}
	}
	if len(rows) > MaxRows {
		res.Note = fmt.Sprintf("showing the first %d of %d rows", MaxRows, len(rows))
		rows = rows[:MaxRows]
	} else if !needAll && res.Matched > len(rows) {
		res.Note = fmt.Sprintf("showing the first %d of %d matches", len(rows), res.Matched)
	}
	res.Columns = cols
	res.Rows = make([][]any, len(rows))
	for i, r := range rows {
		out := make([]any, len(cols))
		for j, c := range cols {
			out[j] = r[c]
		}
		res.Rows[i] = out
	}
	return res, nil
}

func match(r Row, q Query) bool {
	for _, f := range q.Filters {
		if !test(r[f.Field], f) {
			return false
		}
	}
	if len(q.Words) > 0 {
		text := strings.ToLower(fmt.Sprint(r["text"]))
		for _, w := range q.Words {
			if !strings.Contains(text, w) {
				return false
			}
		}
	}
	return true
}

func test(v any, f Filter) bool {
	s := strings.ToLower(str(v))
	want := strings.ToLower(f.Value)
	switch f.Op {
	case ":", "!:":
		hit := false
		for _, w := range strings.Split(want, ",") {
			if s == strings.TrimSpace(w) {
				hit = true
				break
			}
		}
		return hit == (f.Op == ":")
	case "~":
		return strings.Contains(s, want)
	}
	var c int
	if a, ok := num(v); ok {
		b, err := strconv.ParseFloat(f.Value, 64)
		if err != nil {
			return false
		}
		c = cmpF(a, b)
	} else {
		c = strings.Compare(s, want)
		// "day>2026-12-12" should not include 2026-12-12 10:00 when the
		// value is a prefix: compare only as much as was given.
		if len(s) > len(want) && strings.HasPrefix(s, want) {
			c = 0
		}
	}
	switch f.Op {
	case ">":
		return c > 0
	case "<":
		return c < 0
	case ">=":
		return c >= 0
	case "<=":
		return c <= 0
	}
	return false
}

func cmpF(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func group(rows []Row, s Stage) ([]string, []Row) {
	type g struct {
		key  []any
		n    int
		sum  float64
		cnt  int
		best float64
	}
	idx := map[string]*g{}
	var order []*g
	for _, r := range rows {
		key := make([]any, len(s.By))
		parts := make([]string, len(s.By))
		for i, b := range s.By {
			key[i], parts[i] = r[b], str(r[b])
		}
		k := strings.Join(parts, "\x00")
		x := idx[k]
		if x == nil {
			x = &g{key: key, best: math.NaN()}
			idx[k] = x
			order = append(order, x)
		}
		x.n++
		if s.Field != "" {
			if v, ok := num(r[s.Field]); ok {
				x.sum += v
				x.cnt++
				if math.IsNaN(x.best) || s.Kind == "max" && v > x.best || s.Kind == "min" && v < x.best {
					x.best = v
				}
			}
		}
	}
	name := "count"
	if s.Kind != "count" {
		name = s.Kind + "_" + s.Field
	}
	out := make([]Row, 0, len(order))
	for _, x := range order {
		r := Row{}
		for i, b := range s.By {
			r[b] = x.key[i]
		}
		switch s.Kind {
		case "count":
			r[name] = x.n
		case "sum":
			r[name] = round2(x.sum)
		case "avg":
			if x.cnt > 0 {
				r[name] = round2(x.sum / float64(x.cnt))
			}
		case "min", "max":
			if !math.IsNaN(x.best) {
				r[name] = round2(x.best)
			}
		}
		out = append(out, r)
	}
	sortRows(out, name, true)
	return append(append([]string{}, s.By...), name), out
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func sortRows(rows []Row, field string, desc bool) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i][field], rows[j][field]
		var c int
		x, okx := num(a)
		y, oky := num(b)
		switch {
		case okx && oky:
			c = cmpF(x, y)
		case okx != oky: // numbers before blanks
			if okx {
				return true
			}
			return false
		default:
			c = strings.Compare(strings.ToLower(str(a)), strings.ToLower(str(b)))
		}
		if desc {
			return c > 0
		}
		return c < 0
	})
}

// timeText formats times so they compare correctly as text.
func timeText(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05") }
