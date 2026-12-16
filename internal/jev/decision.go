package jev

import (
	"encoding/json"
	"time"
)

// DefaultPricePerMTok is Jev's list price per million input tokens (output
// is free), as quoted in jevcraft's README (2026-10). Override with
// -price; check typesafe.ai for the current figure.
const DefaultPricePerMTok = 0.042

// EstimateTokens guesses a request's input tokens from its JSON size
// (about four bytes a token), for dry runs and when the service reports
// no usage.
func EstimateTokens(req Request) int {
	b, _ := json.Marshal(req)
	return (len(b) + 3) / 4
}

// Decision is one question and what came of it: a line of the flight
// record (data/jev/YYYY-MM-DD.jsonl) and of the dashboard's Jev view.
type Decision struct {
	Time          time.Time          `json:"time"`
	Run           string             `json:"run"`
	Session       int                `json:"session"`
	Name          string             `json:"name"`
	By            string             `json:"by"` // "jev", "stand-in" (dry run), or "only option" (not asked)
	Facts         string             `json:"facts"`
	State         State              `json:"state"`
	Options       []Option           `json:"options"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Choice        string             `json:"choice"`
	Taken         string             `json:"taken"` // what was carried out (differs on none_good)
	LatencyMs     int                `json:"latency_ms"`
	Tokens        int                `json:"tokens"`    // input tokens: reported, or estimated
	Estimated     bool               `json:"estimated"` // Tokens is an estimate
	CostUSD       float64            `json:"cost_usd"`
	Screenshot    string             `json:"screenshot,omitempty"` // file under data/jev/shots
	Outcome       string             `json:"outcome,omitempty"`    // what the action came to (set on the next decision)
	Error         string             `json:"error,omitempty"`
	// Mode is "fight" for a fight step (asked before every move), empty for
	// the floor-level plan. Fight numbers a run's fights; Sight is what was
	// read off the screen for the question.
	Mode  string `json:"mode,omitempty"`
	Fight int    `json:"fight,omitempty"`
	Sight *Sight `json:"sight,omitempty"`
	// The three tiers (cmd/jevbot -strategist claude): Mode "goal" is
	// Claude choosing a standing goal (Asked says why it was asked: start,
	// stuck, died, goal over; Why is Claude's reason), and Mode "pilot" is
	// the deterministic pilot carrying the goal out once more (no model).
	Asked string `json:"asked,omitempty"`
	Why   string `json:"why,omitempty"`
}

// Cost prices tokens at pricePerMTok dollars a million.
func Cost(tokens int, pricePerMTok float64) float64 { return float64(tokens) * pricePerMTok / 1e6 }
