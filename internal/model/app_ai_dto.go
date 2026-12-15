package model

import (
	"bytes"
	"encoding/json"
	"regexp"
	"sort"

	"github.com/econumo/econumo/internal/shared/errs"
)

const (
	AskAIBodyMax          = 131072
	AskAISystemMax        = 8192
	AskAIPromptMax        = 65536
	AskAISchemaMax        = 16384
	AIDecisionBodyMax     = 262144
	AIDecisionQuestionMax = 25
	AIDecisionOptionsMin  = 2
	AIDecisionOptionsMax  = 50
	AIDecisionStateMax    = 16384
	AIDecisionTextMax     = 2048

	AIDecisionYesNo  = "yesno"
	AIDecisionChoice = "choice"
	AIDecisionNone   = "none"
)

var (
	askAISchemaName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	aiDecisionKey   = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)
)

type AskAISchema struct {
	Name string          `json:"name"`
	JSON json.RawMessage `json:"json" swaggertype:"object"`
}

type AskAIRequest struct {
	System string       `json:"system"`
	Prompt string       `json:"prompt"`
	Schema *AskAISchema `json:"schema"`
}

// Validate measures bytes, not characters: the limits bound what is sent to
// the provider.
func (r AskAIRequest) Validate() error {
	switch {
	case len(r.System) > AskAISystemMax:
		return appValidation(tooLongField("system"))
	case r.Prompt == "":
		return appValidation(blankField("prompt"))
	case len(r.Prompt) > AskAIPromptMax:
		return appValidation(tooLongField("prompt"))
	}
	if r.Schema != nil {
		if !askAISchemaName.MatchString(r.Schema.Name) {
			return appValidation(invalidFormatField("schema"))
		}
		if len(r.Schema.Name)+len(r.Schema.JSON) > AskAISchemaMax {
			return appValidation(tooLongField("schema"))
		}
	}
	return nil
}

type AskAIResult struct {
	Text string `json:"text"`
}

type AIDecisionQuestion struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

type MakeAIDecisionRequest struct {
	State     json.RawMessage               `json:"state" swaggertype:"object"`
	Questions map[string]AIDecisionQuestion `json:"questions"`
}

// StateObject is the state to send, nil when the request has none (an
// explicit null included).
func (r MakeAIDecisionRequest) StateObject() json.RawMessage {
	s := bytes.TrimSpace(r.State)
	if len(s) == 0 || string(s) == "null" {
		return nil
	}
	return r.State
}

func (r MakeAIDecisionRequest) Validate() error {
	if s := r.StateObject(); s != nil {
		if len(s) > AIDecisionStateMax {
			return appValidation(tooLongField("state"))
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(s, &obj) != nil || obj == nil {
			return appValidation(invalidFormatField("state"))
		}
	}
	switch {
	case len(r.Questions) == 0:
		return appValidation(blankField("questions"))
	case len(r.Questions) > AIDecisionQuestionMax:
		return appValidation(outOfRangeField("questions"))
	}
	ids := make([]string, 0, len(r.Questions))
	for id := range r.Questions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if f, bad := r.Questions[id].fieldError(id); bad {
			return appValidation(f)
		}
	}
	return nil
}

func (q AIDecisionQuestion) fieldError(id string) (errs.FieldError, bool) {
	const key = "questions"
	switch {
	case !aiDecisionKey.MatchString(id):
		return invalidFormatField(key), true
	case q.Type != AIDecisionYesNo && q.Type != AIDecisionChoice:
		return invalidChoiceField(key), true
	case q.Instructions == "":
		return blankField(key), true
	case len(q.Instructions) > AIDecisionTextMax:
		return tooLongField(key), true
	}
	options := make([]string, 0, len(q.Criteria))
	for option := range q.Criteria {
		options = append(options, option)
	}
	sort.Strings(options)
	for _, option := range options {
		if len(q.Criteria[option]) > AIDecisionTextMax {
			return tooLongField(key), true
		}
		if q.Type == AIDecisionChoice && !aiDecisionKey.MatchString(option) {
			return invalidFormatField(key), true
		}
	}
	if q.Type == AIDecisionYesNo {
		_, hasTrue := q.Criteria["true"]
		_, hasFalse := q.Criteria["false"]
		if len(q.Criteria) != 2 || !hasTrue || !hasFalse {
			return invalidFormatField(key), true
		}
		return errs.FieldError{}, false
	}
	if len(q.Criteria) < AIDecisionOptionsMin || len(q.Criteria) > AIDecisionOptionsMax {
		return outOfRangeField(key), true
	}
	return errs.FieldError{}, false
}

func outOfRangeField(key string) errs.FieldError {
	return errs.FieldError{Key: key, Message: "This value is out of range.", Code: errs.CodeOutOfRange}
}

// AIDecisionAnswer is one answer: a yesno carries value and confidence, a
// choice carries choice, confidence and probabilities, and none (the question
// was not answered usably) carries nothing else.
type AIDecisionAnswer struct {
	Type          string             `json:"type"`
	Value         *float64           `json:"value,omitempty"`
	Choice        string             `json:"choice,omitempty"`
	Confidence    *float64           `json:"confidence,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
}

type MakeAIDecisionResult struct {
	Answers map[string]AIDecisionAnswer `json:"answers"`
}
