package mcp

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/econumo/econumo/internal/shared/activity"
)

const (
	internalErrorText   = `{"message":"Internal error"}`
	tooManyAttemptsText = `{"message":"Too many attempts. Try again later."}`
)

// toolActivity is the receiving middleware around tools/call. It recovers a
// tool's panic for every caller (an SDK goroutine has no recover of its own,
// so a panic would end the process) and, for an OAuth request, records one
// event per tool call from the tool's own goroutine, so a client that hangs
// up mid-call cannot lose it. Protocol traffic records nothing; the HTTP
// middleware leaves admitted /mcp requests to this one.
func toolActivity(sink activity.Sink) sdk.Middleware {
	return func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (result sdk.Result, err error) {
			if method != "tools/call" {
				return next(ctx, method, req)
			}
			action, logName := activity.Generic(activity.KindWrite), "unknown"
			if params, ok := req.GetParams().(*sdk.CallToolParamsRaw); ok {
				if a, known := ToolActionFor(params.Name); known {
					action, logName = a, params.Name
				}
			}
			entry := activity.FromContext(ctx)
			attribution, attributed := entry.Attribution()
			recorded := attributed && sink != nil

			// The ceiling holds whether or not anything records activity.
			if attributed {
				if rerr := entry.ReserveCall(); rerr != nil {
					if recorded {
						sink.Record(activity.Event{Attribution: attribution, Action: activity.Generic(activity.KindWrite),
							Outcome: activity.OutcomeRefused, Folded: true})
					}
					return errorResult(tooManyAttemptsText), nil
				}
			}

			ctx, call := activity.WithCall(ctx, action)
			defer func() {
				var outcome activity.Outcome
				if rec := recover(); rec != nil {
					// Never the recovered value: it can carry financial text or arguments.
					slog.ErrorContext(ctx, "mcp tool panic", "tool", logName, "err_type", fmt.Sprintf("%T", rec),
						"stack", string(debug.Stack()))
					result, err, outcome = errorResult(internalErrorText), nil, activity.OutcomeFailed
				} else {
					outcome = callOutcome(call, result, err)
				}
				if !recorded {
					return
				}
				ev := activity.Event{Attribution: attribution, Action: call.Action(), Outcome: outcome}
				ev.ResourceType, ev.ResourceID = call.Resource()
				sink.Record(ev)
			}()
			return next(ctx, method, req)
		}
	}
}

func callOutcome(call *activity.Call, result sdk.Result, err error) activity.Outcome {
	if err != nil {
		return activity.OutcomeRefused
	}
	if res, ok := result.(*sdk.CallToolResult); ok && res != nil && res.IsError {
		if call.Failed() {
			return activity.OutcomeFailed
		}
		return activity.OutcomeRefused
	}
	return activity.OutcomeOK
}

func errorResult(text string) *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: text}}}
}
