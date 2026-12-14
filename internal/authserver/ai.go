package authserver

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	AskAIDeadline    = 60 * time.Second
	DecideAIDeadline = 30 * time.Second
	AskAIMaxTokens   = 4096
)

func appAINotApproved() error {
	return coded("This app isn't approved to use AI.", errs.CodeAuthServerAppAINotApproved)
}

func appAIUnavailable() error {
	return coded("AI isn't available for this request on this server.", errs.CodeAuthServerAppAIUnavailable)
}

func appAIOff() error {
	return coded("AI is switched off for this account.", errs.CodeAuthServerAppAIOff)
}

func appAIFailed() error {
	return coded("The AI request failed. Try again later.", errs.CodeAuthServerAppAIFailed)
}

func (s *Service) SetAppAI(a AppAI) { s.appAI = a }

// SetAppAIDeadlines replaces the provider deadlines of ask-ai and
// make-ai-decision; tests shorten them.
func (s *Service) SetAppAIDeadlines(ask, decide time.Duration) {
	s.askDeadline, s.decideDeadline = ask, decide
}

// AppAIDeadline is the provider deadline of the route; the handler keeps the
// response writable past it.
func (s *Service) AppAIDeadline(decisions bool) time.Duration {
	if decisions {
		return s.decideDeadline
	}
	return s.askDeadline
}

// AdmitAppAI runs before the body is read: the grant check in a short
// transaction, then the charge, then whether this server can answer the kind
// of call. A refusal before the charge costs the app nothing.
func (s *Service) AdmitAppAI(ctx context.Context, userID, clientID, tokenID vo.Id, decisions bool) error {
	if err := s.checkAppAI(ctx, userID, clientID, tokenID, false); err != nil {
		return err
	}
	if err := s.chargeAppAI(userID, clientID); err != nil {
		return err
	}
	if s.appAI.Users == nil || (decisions && s.appAI.Decider == nil) || (!decisions && s.appAI.Asker == nil) {
		return appAIUnavailable()
	}
	return nil
}

// checkAppAI takes the user row lock, then the client share lock (inside
// lockAppGrant), and requires the current approval to grant ai on a client
// that is global right now. withUser also requires the user's AI to be active,
// read in the same transaction. The transaction ends before any provider call.
func (s *Service) checkAppAI(ctx context.Context, userID, clientID, tokenID vo.Id, withUser bool) error {
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if _, err := s.creds.LockForOAuth(ctx, userID); err != nil {
			return err
		}
		in, c, err := s.lockAppGrant(ctx, userID, clientID, tokenID)
		if err != nil {
			return err
		}
		if !in.Granted.Has(model.PermissionAI) || !c.IsGlobal {
			return appAINotApproved()
		}
		if !withUser {
			return nil
		}
		if s.appAI.Users == nil {
			return appAIUnavailable()
		}
		active, err := s.appAI.Users.AIActive(ctx, userID)
		if err != nil {
			return err
		}
		if !active {
			return appAIOff()
		}
		return nil
	})
}

// recheckAppAI runs right before each provider request: an approval replaced,
// ai withdrawn or the user's AI switched off since admission sends nothing.
func (s *Service) recheckAppAI(ctx context.Context, userID, clientID, tokenID vo.Id) error {
	return s.checkAppAI(ctx, userID, clientID, tokenID, true)
}

func (s *Service) chargeAppAI(userID, clientID vo.Id) error {
	key := userID.String() + ":" + clientID.String()
	s.aiMu.Lock()
	defer s.aiMu.Unlock()
	minute, day := s.appAI.Minute, s.appAI.Day
	if minute != nil {
		if err := minute.Reserve(RateScopeAppAI, key); err != nil {
			return err
		}
	}
	if day != nil {
		if err := day.Reserve(RateScopeAppAI, key); err != nil {
			if minute != nil {
				minute.Release(RateScopeAppAI, key)
			}
			return err
		}
	}
	return nil
}

func logAppAIFailure(ctx context.Context, userID, clientID vo.Id, err error) {
	attrs := append([]any{"user_id", userID.String(), "client_id", clientID.String()}, ai.LogAttrs(err)...)
	slog.WarnContext(ctx, "app AI call failed", attrs...)
}

// AskAI sends the app's prompt as one request. A schema is enforced or the
// call is refused: it is never dropped.
func (s *Service) AskAI(ctx context.Context, userID, clientID, tokenID vo.Id, req model.AskAIRequest) (model.AskAIResult, error) {
	var schema *ai.Schema
	if req.Schema != nil {
		schema = &ai.Schema{Name: req.Schema.Name, JSON: req.Schema.JSON}
		if err := schema.Check(); err != nil {
			// The path names the app's schema and properties: it goes to the
			// caller only, never to Msg, which the access log records.
			return model.AskAIResult{}, errs.NewValidation("Validation failed", errs.FieldError{Key: "schema", Message: err.Error()})
		}
		if !s.appAI.Schemas {
			return model.AskAIResult{}, appAIUnavailable()
		}
	}
	if s.appAI.Asker == nil {
		return model.AskAIResult{}, appAIUnavailable()
	}
	if err := s.recheckAppAI(ctx, userID, clientID, tokenID); err != nil {
		return model.AskAIResult{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, s.askDeadline)
	defer cancel()
	text, err := s.appAI.Asker.AskStrict(callCtx, userID.String(), req.System, req.Prompt, schema, AskAIMaxTokens)
	if err != nil {
		logAppAIFailure(ctx, userID, clientID, err)
		if errors.Is(err, ai.ErrSchemaUnsupported) || errors.Is(err, ai.ErrSchemaRejected) {
			return model.AskAIResult{}, appAIUnavailable()
		}
		return model.AskAIResult{}, appAIFailed()
	}
	if schema != nil && !json.Valid([]byte(text)) {
		logAppAIFailure(ctx, userID, clientID, ai.ErrMalformedResponse)
		return model.AskAIResult{}, appAIFailed()
	}
	return model.AskAIResult{Text: text}, nil
}

// MakeAIDecision asks the provider's decisions endpoint once. Every asked
// question is answered: an answer that is not a usable verdict is none.
func (s *Service) MakeAIDecision(ctx context.Context, userID, clientID, tokenID vo.Id, req model.MakeAIDecisionRequest) (model.MakeAIDecisionResult, error) {
	dr := ai.DecisionRequest{Questions: make(map[string]ai.Question, len(req.Questions))}
	// Assigned only when present: a nil RawMessage in the interface would be
	// sent as null, which the provider refuses, instead of {}.
	if state := req.StateObject(); state != nil {
		dr.State = state
	}
	for id, q := range req.Questions {
		t := ai.QuestionChoice
		if q.Type == model.AIDecisionYesNo {
			t = ai.QuestionNoul
		}
		dr.Questions[id] = ai.Question{Type: t, Instructions: q.Instructions, Criteria: q.Criteria}
	}
	if s.appAI.Decider == nil {
		return model.MakeAIDecisionResult{}, appAIUnavailable()
	}
	if err := s.recheckAppAI(ctx, userID, clientID, tokenID); err != nil {
		return model.MakeAIDecisionResult{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, s.decideDeadline)
	defer cancel()
	answers, err := s.appAI.Decider.Decide(callCtx, userID.String(), dr)
	if err != nil {
		logAppAIFailure(ctx, userID, clientID, err)
		return model.MakeAIDecisionResult{}, appAIFailed()
	}
	out := model.MakeAIDecisionResult{Answers: make(map[string]model.AIDecisionAnswer, len(req.Questions))}
	for id, q := range req.Questions {
		a, ok := answers[id]
		out.Answers[id] = decisionAnswer(q, a, ok)
	}
	return out, nil
}

func decisionAnswer(q model.AIDecisionQuestion, a ai.Answer, answered bool) model.AIDecisionAnswer {
	none := model.AIDecisionAnswer{Type: model.AIDecisionNone}
	if !answered || a.Refused() {
		return none
	}
	confidence := a.Confidence
	switch q.Type {
	case model.AIDecisionYesNo:
		if a.Type != ai.QuestionNoul || !a.HasNoul {
			return none
		}
		value := a.Noul
		return model.AIDecisionAnswer{Type: model.AIDecisionYesNo, Value: &value, Confidence: &confidence}
	case model.AIDecisionChoice:
		if _, ok := q.Criteria[a.Choice]; a.Type != ai.QuestionChoice || !ok {
			return none
		}
		var probs map[string]float64
		for option, p := range a.Probabilities {
			if _, ok := q.Criteria[option]; ok {
				if probs == nil {
					probs = map[string]float64{}
				}
				probs[option] = p
			}
		}
		return model.AIDecisionAnswer{Type: model.AIDecisionChoice, Choice: a.Choice, Confidence: &confidence, Probabilities: probs}
	}
	return none
}
