package cli

import (
	"context"
	"fmt"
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
	if !c.cfg.AIDecisionsEnabled {
		fmt.Println("AI decisions are not configured (ECONUMO_AI_DSN decision_model); nothing to do")
		return nil
	}

	type target struct {
		id    vo.Id
		label string
	}
	var targets []target
	if a.all {
		ids, err := c.user.AdminActiveUserIDs(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			targets = append(targets, target{id, id.String()})
		}
	} else {
		u, _, err := c.user.AdminShowUser(ctx, a.email)
		if err != nil {
			return err
		}
		targets = append(targets, target{u.ID, a.email})
	}

	svc, err := server.OnboardingService(c.cfg, c.db)
	if err != nil {
		return err
	}

	var changed, skipped, failed int
	for _, t := range targets {
		res, err := svc.ReassignCategoryIcons(ctx, t.id, a.dryRun)
		if err != nil {
			failed++
			fmt.Printf("%s: failed (%s)\n", t.label, errType(err))
			continue
		}
		if res.Skipped {
			skipped++
			fmt.Printf("%s: skipped (AI off)\n", t.label)
			continue
		}
		if len(res.Changes) > 0 {
			changed++
		}
		fmt.Printf("%s: %d changed, %d kept\n", t.label, len(res.Changes), res.Kept)
		if a.dryRun {
			printIconChanges(res)
		}
	}
	fmt.Printf("Done: %d users changed, %d skipped, %d failed\n", changed, skipped, failed)
	if failed > 0 {
		return fmt.Errorf("%d users failed", failed)
	}
	return nil
}

func printIconChanges(res *model.IconReassignResult) {
	for _, ch := range res.Changes {
		fmt.Printf("  %s: %s -> %s\n", ch.ID, ch.From, ch.To)
	}
}

// errType names an error's type without its text, which for an AI provider
// failure may echo the request.
func errType(err error) string {
	attrs := ai.LogAttrs(err)
	for i := 0; i+1 < len(attrs); i += 2 {
		if k, _ := attrs[i].(string); k == "err_type" {
			if v, ok := attrs[i+1].(string); ok {
				return v
			}
		}
	}
	return fmt.Sprintf("%T", err)
}
