package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
)

const reassignUsage = "icons:reassign --categories (<email> | --all) [--dry-run]"

func iconCommands() []command {
	return []command{{
		name:    "icons:reassign",
		summary: "Re-pick category icons with AI: " + reassignUsage,
		run:     runIconsReassign,
	}}
}

type reassignArgs struct {
	categories, all, dryRun bool
	email                   string
}

func parseReassignArgs(args []string) (reassignArgs, error) {
	var a reassignArgs
	for _, arg := range args {
		switch {
		case arg == "--categories":
			a.categories = true
		case arg == "--all":
			a.all = true
		case arg == "--dry-run":
			a.dryRun = true
		case arg == "-v" || arg == "-vv" || arg == "-vvv" || arg == "-q":
		case strings.HasPrefix(arg, "-"):
			return a, usageErr(reassignUsage)
		case a.email != "":
			return a, usageErr(reassignUsage)
		default:
			a.email = strings.TrimSpace(arg)
		}
	}
	if !a.categories || a.all == (a.email != "") {
		return a, usageErr(reassignUsage)
	}
	return a, nil
}

func runIconsReassign(ctx context.Context, c *container, args []string) error {
	a, err := parseReassignArgs(args)
	if err != nil {
		return err
	}
	type target struct {
		id    vo.Id
		label string
	}
	var targets []target
	if !a.all {
		u, _, err := c.user.AdminShowUser(ctx, a.email)
		if err != nil {
			return err
		}
		targets = append(targets, target{u.ID, a.email})
	}
	if !c.cfg.AIDecisionsEnabled {
		fmt.Println("AI decisions are not configured (ECONUMO_AI_DSN decision_model); nothing to do")
		return nil
	}
	if a.all {
		ids, err := c.user.AdminActiveUserIDs(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			targets = append(targets, target{id, id.String()})
		}
	}

	svc, err := server.OnboardingService(c.cfg, c.db)
	if err != nil {
		return err
	}

	var changed, skipped, failed int
	for _, t := range targets {
		res, err := svc.ReassignCategoryIcons(ctx, t.id, a.dryRun)
		switch printReassign(os.Stdout, t.label, res, err, a.dryRun) {
		case outcomeFailed:
			failed++
		case outcomeSkipped:
			skipped++
		case outcomeChanged:
			changed++
		}
	}
	fmt.Println(doneLine(changed, skipped, failed, a.dryRun))
	if failed > 0 {
		return fmt.Errorf("%d users failed", failed)
	}
	return nil
}

type reassignOutcome int

const (
	outcomeUnchanged reassignOutcome = iota
	outcomeChanged
	outcomeSkipped
	outcomeFailed
)

// printReassign writes one user's result. A failed run can still carry the
// writes that applied, so its counts are printed with the failure.
func printReassign(w io.Writer, label string, res *model.IconReassignResult, err error, dryRun bool) reassignOutcome {
	switch {
	case err != nil:
		if res == nil {
			fmt.Fprintf(w, "%s: failed (%s)\n", label, errDetail(err))
		} else {
			fmt.Fprintf(w, "%s: failed (%s) after %s\n", label, errDetail(err), counts(res, dryRun))
			printIconChanges(w, res, dryRun)
		}
		return outcomeFailed
	case res.Skipped:
		fmt.Fprintf(w, "%s: skipped (AI off)\n", label)
		return outcomeSkipped
	}
	fmt.Fprintln(w, userLine(label, res, dryRun))
	printIconChanges(w, res, dryRun)
	if len(res.Changes) > 0 {
		return outcomeChanged
	}
	return outcomeUnchanged
}

func printIconChanges(w io.Writer, res *model.IconReassignResult, dryRun bool) {
	if !dryRun {
		return
	}
	for _, ch := range res.Changes {
		fmt.Fprintf(w, "  %s: %s -> %s\n", ch.ID, ch.From, ch.To)
	}
}

func counts(res *model.IconReassignResult, dryRun bool) string {
	verb := "changed"
	if dryRun {
		verb = "would change"
	}
	return fmt.Sprintf("%d %s, %d kept", len(res.Changes), verb, res.Kept)
}

func userLine(label string, res *model.IconReassignResult, dryRun bool) string {
	return label + ": " + counts(res, dryRun)
}

func doneLine(changed, skipped, failed int, dryRun bool) string {
	verb := "changed"
	if dryRun {
		verb = "would change"
	}
	return fmt.Sprintf("Done: %d users %s, %d skipped, %d failed", changed, verb, skipped, failed)
}

// errDetail names an error's type and, for an AI provider's HTTP failure, its
// numeric status, never the error text, which may echo the request.
func errDetail(err error) string {
	attrs := ai.LogAttrs(err)
	name, status := fmt.Sprintf("%T", err), 0
	for i := 0; i+1 < len(attrs); i += 2 {
		switch k, _ := attrs[i].(string); k {
		case "err_type":
			if v, ok := attrs[i+1].(string); ok {
				name = v
			}
		case "status":
			if v, ok := attrs[i+1].(int); ok {
				status = v
			}
		}
	}
	if status != 0 {
		return fmt.Sprintf("%s, status %d", name, status)
	}
	return name
}
