package cli

import (
	"context"
	"fmt"
)

func connectionCommands() []command {
	return []command{
		{
			name:    "connection:connect-all",
			summary: "Connect every active user with a verified email to every other one (what ECONUMO_AUTO_CONNECT does for new users)",
			run: func(ctx context.Context, c *container, args []string) error {
				n, err := connectAll(ctx, c)
				if err != nil {
					return err
				}
				fmt.Printf("Connected %d new pair(s)\n", n)
				return nil
			},
		},
	}
}

// connectAll links every pair of auto-connect candidates (active, verified
// email) that is not linked in both directions yet and returns how many pairs
// it completed. A pair with only one direction (an interrupted ConnectUsers) is
// repaired, not skipped.
func connectAll(ctx context.Context, c *container) (int, error) {
	ids, err := c.users.ListConnectableUserIDs(ctx)
	if err != nil {
		return 0, err
	}
	links := make(map[string]map[string]bool, len(ids))
	for _, id := range ids {
		linked, err := c.links.ConnectedUserIDs(ctx, id)
		if err != nil {
			return 0, err
		}
		have := make(map[string]bool, len(linked))
		for _, l := range linked {
			have[l.String()] = true
		}
		links[id.String()] = have
	}
	created := 0
	for i, a := range ids {
		for _, b := range ids[i+1:] {
			if links[a.String()][b.String()] && links[b.String()][a.String()] {
				continue
			}
			if err := c.links.ConnectUsers(ctx, a, b); err != nil {
				return created, err
			}
			created++
		}
	}
	return created, nil
}
