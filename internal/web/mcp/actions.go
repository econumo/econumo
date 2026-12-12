package mcp

import (
	"fmt"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/econumo/econumo/internal/shared/activity"
)

// ToolAction is a tool's activity subject and verb. It is private metadata:
// nothing of it reaches the tool definition clients see.
type ToolAction struct {
	Subject activity.Subject
	Verb    activity.Verb
}

var toolActions = struct {
	sync.Mutex
	byName map[string]activity.Action
}{byName: map[string]activity.Action{}}

// AddTool registers the tool with the SDK and records its action. The kind
// follows the read-only annotation. Every server build re-registers the same
// tools, so the same action again is a no-op; a mismatch is a programming
// error and panics at registration.
func AddTool[In, Out any](s *sdk.Server, t *sdk.Tool, a ToolAction, h sdk.ToolHandlerFor[In, Out]) {
	recordToolAction(t, a)
	sdk.AddTool(s, t, h)
}

func recordToolAction(t *sdk.Tool, a ToolAction) {
	kind := activity.KindWrite
	if t.Annotations != nil && t.Annotations.ReadOnlyHint {
		kind = activity.KindRead
	}
	action := activity.Action{Subject: a.Subject, Verb: a.Verb, Kind: kind}
	switch {
	case !a.Subject.Valid() || !a.Verb.Valid():
		panic(fmt.Sprintf("mcp tool %s: subject %q or verb %q is not an activity code", t.Name, a.Subject, a.Verb))
	case action.IsGeneric():
		panic(fmt.Sprintf("mcp tool %s: the generic action is reserved for unknown tools", t.Name))
	case kind == activity.KindRead && a.Verb != activity.VerbRead:
		panic(fmt.Sprintf("mcp tool %s: a read-only tool's verb must be read, got %q", t.Name, a.Verb))
	case kind == activity.KindWrite && a.Verb == activity.VerbRead:
		panic(fmt.Sprintf("mcp tool %s: a write tool's verb must not be read", t.Name))
	}

	toolActions.Lock()
	defer toolActions.Unlock()
	if prev, ok := toolActions.byName[t.Name]; ok && prev != action {
		panic(fmt.Sprintf("mcp tool %s: registered again with another action", t.Name))
	}
	toolActions.byName[t.Name] = action
}

// ToolActionFor returns the action a tool was registered with.
func ToolActionFor(name string) (activity.Action, bool) {
	toolActions.Lock()
	defer toolActions.Unlock()
	a, ok := toolActions.byName[name]
	return a, ok
}
