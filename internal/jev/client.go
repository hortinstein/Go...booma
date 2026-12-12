// Package jev is a context harness for driving a PSO character with Jev,
// TypeSafe's System One decision model, the way jevcraft drives a Minecraft
// bot (github.com/mrubens/jevcraft): code lists what the character can
// really do right now, each option priced in seconds and in progress toward
// the goal; Jev returns a probability for every option and never writes
// text; code checks the pick was offered and carries it out.
//
// In PSO Ver.2 the game runs on the Dreamcast client, so a real emulator
// plays: BoGoma's world telemetry is the bot's eyes (positions, floors,
// enemy hits and kills from the packets, enemy placements from the disc)
// and cmd/jevbot presses the pad.
package jev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// Question is one System One question. Type "choice": Jev returns a
// probability for each key of Criteria, whose values say what the option
// is (what it does, costs and gains).
type Question struct {
	Type         string            `json:"type"`
	Instructions any               `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

// Request is the body of POST /v1/systemone.
type Request struct {
	State     any                 `json:"state"`
	Questions map[string]Question `json:"questions"`
	Model     string              `json:"model,omitempty"`
}

// Answer is Jev's answer to one question.
type Answer struct {
	Choice        string             `json:"choice"`
	Probabilities map[string]float64 `json:"probabilities"`
}

// Response is the service's reply. Usage is kept as sent; InputTokens
// reads the input token count from it.
type Response struct {
	Answers map[string]Answer `json:"answers"`
	Usage   json.RawMessage   `json:"usage,omitempty"`
}

// InputTokens returns the input token count the service reported, or 0.
func (r Response) InputTokens() int {
	var u map[string]any
	if json.Unmarshal(r.Usage, &u) != nil {
		return 0
	}
	for _, k := range []string{"input_tokens", "prompt_tokens", "inputTokens"} {
		if v, ok := u[k].(float64); ok {
			return int(v)
		}
	}
	return 0
}

// Decider answers questions: the TypeSafe service, or a declared stand-in.
type Decider interface {
	Decide(ctx context.Context, req Request) (Response, error)
	Name() string // "jev" or "stand-in", recorded with every decision
}

// Client calls TypeSafe's System One endpoint.
type Client struct {
	Endpoint string
	APIKey   string
	Model    string
	HTTP     *http.Client
	Retries  int
}

// NewClient reads TYPESAFE_API_KEY, TYPESAFE_BASE_URL and
// TYPESAFE_DEFAULT_MODEL (as jevcraft does).
func NewClient() (*Client, error) {
	key := os.Getenv("TYPESAFE_API_KEY")
	if key == "" {
		return nil, errors.New("no TypeSafe key: set TYPESAFE_API_KEY (get one at https://typesafe.ai/), or run with -dry-run")
	}
	base := os.Getenv("TYPESAFE_BASE_URL")
	if base == "" {
		base = "https://api.typesafe.ai"
	}
	model := os.Getenv("TYPESAFE_DEFAULT_MODEL")
	if model == "" {
		model = "jev-latest"
	}
	return &Client{Endpoint: base + "/v1/systemone", APIKey: key, Model: model, HTTP: &http.Client{Timeout: 10 * time.Second}, Retries: 2}, nil
}

func (c *Client) Name() string { return "jev" }

// StatusError is a non-2xx reply.
type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string { return fmt.Sprintf("TypeSafe %d: %.300s", e.Status, e.Body) }

func retryable(status int) bool {
	switch status {
	case 408, 429, 500, 502, 503, 504, 529:
		return true
	}
	return false
}

// Decide sends the questions, retrying timeouts and 408/429/5xx with
// backoff. There is no fallback: an error goes back to the caller, which
// holds and asks again (jevcraft note 707).
func (c *Client) Decide(ctx context.Context, req Request) (Response, error) {
	if req.Model == "" {
		req.Model = c.Model
	}
	body, err := json.Marshal(req)
	if err != nil {
		return Response{}, err
	}
	var last error
	for attempt := 0; attempt <= c.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Response{}, ctx.Err()
			case <-time.After(time.Duration(500<<(attempt-1)) * time.Millisecond):
			}
		}
		hr, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
		hr.Header.Set("Authorization", "Bearer "+c.APIKey)
		hr.Header.Set("Content-Type", "application/json")
		res, err := c.HTTP.Do(hr)
		if err != nil {
			last = err
			continue
		}
		text, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode/100 != 2 {
			last = &StatusError{res.StatusCode, string(text)}
			if retryable(res.StatusCode) {
				continue
			}
			return Response{}, last
		}
		var out Response
		if err := json.Unmarshal(text, &out); err != nil {
			return Response{}, err
		}
		return PickByDistribution(out), nil
	}
	return Response{}, last
}

// PickByDistribution makes each answer's Choice the option with the highest
// probability. The service's choice field has been seen a hundredth below
// another option (jevcraft note 623); what is taken must be the top one.
func PickByDistribution(r Response) Response {
	for id, a := range r.Answers {
		best, top := a.Choice, a.Probabilities[a.Choice]
		for k, p := range a.Probabilities {
			if p > top {
				best, top = k, p
			}
		}
		a.Choice = best
		r.Answers[id] = a
	}
	return r
}

// StandIn is a declared stand-in for dry runs and tests: it gives each
// option its Prior (set by the code that builds the option) as the
// probability. It is not Jev, and every decision it makes is recorded as
// "stand-in".
type StandIn struct{ Priors map[string]float64 }

func (s StandIn) Name() string { return "stand-in" }

func (s StandIn) Decide(_ context.Context, req Request) (Response, error) {
	out := Response{Answers: map[string]Answer{}}
	for id, q := range req.Questions {
		a := Answer{Probabilities: map[string]float64{}}
		total := 0.0
		for k := range q.Criteria {
			total += s.Priors[k] + 0.01
		}
		for k := range q.Criteria {
			a.Probabilities[k] = (s.Priors[k] + 0.01) / total
		}
		out.Answers[id] = a
	}
	return PickByDistribution(out), nil
}
