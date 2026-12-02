package cli

import (
	"context"
	"fmt"
)

func connectionCommands() []command {
	return []command{
		{
			name:    "connection:connect-all",
			summary: "Connect every active user to every other active user (what ECONUMO_AUTO_CONNECT does for new users)",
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

// connectAll links every pair of active users that is not linked yet and
// returns how many pairs it created.
func connectAll(ctx context.Context, c *container) (int, error) {
	ids, err := c.users.ListActiveUserIDs(ctx)
	if err != nil {
		return 0, err
	}
	created := 0
	for i, a := range ids {
		linked, err := c.links.ConnectedUserIDs(ctx, a)
		if err != nil {
			return created, err
		}
		have := make(map[string]bool, len(linked))
		for _, l := range linked {
			have[l.String()] = true
		}
		for _, b := range ids[i+1:] {
			if have[b.String()] {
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
