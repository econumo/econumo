package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
)

const decisionsDialect = "decisions"

const (
	QuestionNoul   = "noul"
	QuestionChoice = "choice"
)

// MaxDecisionQuestions is the most questions one decisions request may carry
// (the provider refuses more).
const MaxDecisionQuestions = 200

// MaxDecisionChoices is the most options one choice question may carry (the
// provider refuses 256).
const MaxDecisionChoices = 255

// decideParallel bounds the parts of one DecideAll in flight at once.
const decideParallel = 4

// Question is one decision asked about the request's state. For a noul
// question Criteria holds the "true" and "false" descriptions; for a choice
// it maps each option key to its description.
type Question struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria,omitempty"`
}

// DecisionRequest is one batch of questions about a shared state. State is
// marshalled as JSON and must hold only allowlisted facts.
type DecisionRequest struct {
	State     any
	Questions map[string]Question
}

// Answer is the provider's answer to one question. A refusal, a missing answer
// or an unexpected type means "not answered", never a verdict. Probabilities
// holds a choice answer's probability per option key, when the provider sent
// them. HasNoul tells a noul answer of 0 from one without a noul value.
type Answer struct {
	Type          string             `json:"type"`
	Noul          float64            `json:"noul"`
	Choice        string             `json:"choice"`
	Confidence    float64            `json:"confidence"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	HasNoul       bool               `json:"-"`
}

// UnmarshalJSON reads probabilities on their own: an unreadable probabilities
// field leaves them empty and keeps the rest of the answer.
func (a *Answer) UnmarshalJSON(raw []byte) error {
	type plain Answer
	var v struct {
		plain
		Probabilities json.RawMessage `json:"probabilities"`
		Noul          json.RawMessage `json:"noul"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	*a = Answer(v.plain)
	a.Probabilities = nil
	if len(v.Noul) > 0 && string(v.Noul) != "null" {
		if err := json.Unmarshal(v.Noul, &a.Noul); err != nil {
			return err
		}
		a.HasNoul = true
	}
	var probs map[string]float64
	if len(v.Probabilities) > 0 && json.Unmarshal(v.Probabilities, &probs) == nil && len(probs) > 0 {
		a.Probabilities = probs
	}
	return nil
}

func (a Answer) Refused() bool { return a.Type == "refusal" }

type Decider interface {
	Decide(ctx context.Context, userID string, req DecisionRequest) (map[string]Answer, error)
}

type decisionPayload struct {
	Model     string              `json:"model"`
	State     any                 `json:"state"`
	Questions map[string]Question `json:"questions"`
}

type decisionReply struct {
	Answers map[string]json.RawMessage `json:"answers"`
}

var (
	errDecisionsOff     = errors.New("ai: decisions are not configured")
	errDecisionPanicked = errors.New("ai: a decisions request panicked")
	errTooManyQuestions = fmt.Errorf("ai: a decisions request carries at most %d questions", MaxDecisionQuestions)
	errTooManyChoices   = fmt.Errorf("ai: a choice question carries at most %d options", MaxDecisionChoices)
)

// Decide sends one decisions request on behalf of userID and returns the
// answers keyed by question id. Like Complete, errors carry the HTTP status
// only: the body may echo the state or the key.
func (c *Client) Decide(ctx context.Context, userID string, req DecisionRequest) (map[string]Answer, error) {
	if c.cfg.DecisionsURL == "" || c.cfg.DecisionModel == "" {
		return nil, errDecisionsOff
	}
	if len(req.Questions) == 0 {
		return map[string]Answer{}, nil
	}
	if len(req.Questions) > MaxDecisionQuestions {
		return nil, errTooManyQuestions
	}
	for _, q := range req.Questions {
		if len(q.Criteria) > MaxDecisionChoices {
			return nil, errTooManyChoices
		}
	}
	state := req.State
	if state == nil {
		// The provider refuses a null state.
		state = struct{}{}
	}
	body, err := json.Marshal(decisionPayload{Model: c.cfg.DecisionModel, State: state, Questions: req.Questions})
	if err != nil {
		return nil, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.DecisionsURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	if err := c.setBearer(hr, userID); err != nil {
		return nil, err
	}
	raw, status, err := do(c.decisions, hr)
	if err != nil {
		return nil, err
	}
	if status/100 != 2 {
		return nil, &HTTPError{StatusCode: status, Dialect: decisionsDialect}
	}
	var out decisionReply
	if err := json.Unmarshal(raw, &out); err != nil || out.Answers == nil {
		return nil, ErrMalformedResponse
	}
	answers := make(map[string]Answer, len(out.Answers))
	for id, rawAnswer := range out.Answers {
		var a Answer
		// One unreadable answer leaves only that question unanswered.
		if json.Unmarshal(rawAnswer, &a) == nil {
			answers[id] = a
		}
	}
	return answers, nil
}

// DecideAll splits req into parts of at most perRequest questions (and never
// more than MaxDecisionQuestions), each with the same state, runs up to four
// at a time and merges the answers. A failed part loses only its own answers:
// the result holds every answer received, and the error joins the failures.
func DecideAll(ctx context.Context, d Decider, userID string, req DecisionRequest, perRequest int) (map[string]Answer, error) {
	return DecideAllParts(ctx, d, userID, req, perRequest, nil)
}

// DecideAllParts is DecideAll with each part's state built by stateFor from
// that part's sorted question ids (req.State is then unused), right before
// the part is sent; a part stateFor declines (ok false) is not sent and is no
// error. A nil stateFor sends req.State with every part.
func DecideAllParts(ctx context.Context, d Decider, userID string, req DecisionRequest, perRequest int, stateFor func(ctx context.Context, ids []string) (state any, ok bool)) (map[string]Answer, error) {
	if perRequest <= 0 || perRequest > MaxDecisionQuestions {
		perRequest = MaxDecisionQuestions
	}
	ids := make([]string, 0, len(req.Questions))
	for id := range req.Questions {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		out  = make(map[string]Answer, len(ids))
		errs []error
		sem  = make(chan struct{}, decideParallel)
	)
	for part := range slices.Chunk(ids, perRequest) {
		qs := make(map[string]Question, len(part))
		for _, id := range part {
			qs[id] = req.Questions[id]
		}
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			answers, sent, err := decidePart(ctx, d, userID, func() (DecisionRequest, bool) {
				if stateFor == nil {
					return DecisionRequest{State: req.State, Questions: qs}, true
				}
				state, ok := stateFor(ctx, part)
				return DecisionRequest{State: state, Questions: qs}, ok
			})
			if !sent && err == nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			for id, a := range answers {
				if _, asked := qs[id]; asked {
					out[id] = a
				}
			}
		})
	}
	wg.Wait()
	return out, errors.Join(errs...)
}

// decidePart builds one part's request and sends it, unless build declines
// (sent false); a panic in either becomes its error: it runs on a goroutine of
// its own, where the caller's recover cannot reach. The panic value is
// dropped, as it can carry request text.
func decidePart(ctx context.Context, d Decider, userID string, build func() (DecisionRequest, bool)) (answers map[string]Answer, sent bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			answers, sent, err = nil, false, errDecisionPanicked
		}
	}()
	req, ok := build()
	if !ok {
		return nil, false, nil
	}
	answers, err = d.Decide(ctx, userID, req)
	return answers, true, err
}
