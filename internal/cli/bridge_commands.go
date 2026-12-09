package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// bridgeStore is an interface only so a test can fail one write of a command.
type bridgeStore interface {
	ListBridgeConnections(ctx context.Context) ([]importsrepo.BridgeConnections, error)
	ListSourceIDsByProvider(ctx context.Context, provider string) ([]vo.Id, error)
	RenameSourcesProvider(ctx context.Context, from, to, name string) (int, error)
	RenameRunsProvider(ctx context.Context, from, to string) error
	DeleteSource(ctx context.Context, id vo.Id) error
}

const bridgeDeleteUsage = "bridge:delete <name> [--force]"

func bridgeCommands() []command {
	return []command{
		{
			name:    "bridge:list",
			summary: "List import bridges and their connections",
			run: func(ctx context.Context, c *container, args []string) error {
				if len(args) != 0 {
					return usageErr("bridge:list")
				}
				return bridgeList(ctx, c, os.Stdout)
			},
		},
		{
			name:    "bridge:rename",
			summary: "Move every connection of a bridge to a new name",
			run: func(ctx context.Context, c *container, args []string) error {
				if len(args) != 2 {
					return usageErr("bridge:rename <old name> <new name>")
				}
				return bridgeRename(ctx, c, os.Stdout, args[0], args[1])
			},
		},
		{
			name:    "bridge:delete",
			summary: "Delete every connection of a bridge that is no longer configured",
			run: func(ctx context.Context, c *container, args []string) error {
				name, force, err := parseBridgeDeleteArgs(args)
				if err != nil {
					return err
				}
				return bridgeDelete(ctx, c, os.Stdout, name, force)
			},
		},
	}
}

func parseBridgeDeleteArgs(args []string) (name string, force bool, err error) {
	var names []string
	for _, a := range args {
		if a == "--force" {
			if force {
				return "", false, usageErr(bridgeDeleteUsage)
			}
			force = true
			continue
		}
		names = append(names, a)
	}
	if len(names) != 1 {
		return "", false, usageErr(bridgeDeleteUsage)
	}
	return names[0], force, nil
}

func bridgeList(ctx context.Context, c *container, w io.Writer) error {
	stored, err := c.bridges.ListBridgeConnections(ctx)
	if err != nil {
		return err
	}
	counts := make(map[string]int, len(stored))
	for _, s := range stored {
		counts[s.Provider] = s.Count
	}
	line := func(name, state string, n int) {
		fmt.Fprintf(w, "%-32s  %-14s  %d connection(s)\n", name, state, n)
	}
	configured := make(map[string]bool, len(c.cfg.ImportBridges))
	for _, b := range c.cfg.ImportBridges {
		configured[b.Provider()] = true
		line(b.Name, "configured", counts[b.Provider()])
	}
	printed := len(c.cfg.ImportBridges)
	for _, s := range stored {
		if configured[s.Provider] {
			continue
		}
		line(strings.TrimPrefix(s.Provider, model.ImportBridgeProviderPrefix), "not configured", s.Count)
		printed++
	}
	if printed == 0 {
		fmt.Fprintln(w, "No bridges.")
	}
	return nil
}

func bridgeIDOf(name string) (string, error) {
	id, ok := model.ImportBridgeID(name)
	if !ok {
		return "", fmt.Errorf("%q is not a valid bridge name", name)
	}
	return id, nil
}

func bridgeRename(ctx context.Context, c *container, w io.Writer, oldName, newName string) error {
	oldName, newName = strings.TrimSpace(oldName), strings.TrimSpace(newName)
	oldID, err := bridgeIDOf(oldName)
	if err != nil {
		return err
	}
	newID, err := bridgeIDOf(newName)
	if err != nil {
		return err
	}
	if oldID == newID {
		return fmt.Errorf("both names have the id %q: only the setting needs changing", oldID)
	}
	from, to := model.ImportBridgeProvider(oldID), model.ImportBridgeProvider(newID)
	var moved int
	err = c.tx.WithTx(ctx, func(ctx context.Context) error {
		existing, err := c.bridges.ListSourceIDsByProvider(ctx, from)
		if err != nil {
			return err
		}
		if len(existing) == 0 {
			return fmt.Errorf("no connection uses %s", from)
		}
		taken, err := c.bridges.ListSourceIDsByProvider(ctx, to)
		if err != nil {
			return err
		}
		if len(taken) > 0 {
			return fmt.Errorf("%s already has connections", to)
		}
		if moved, err = c.bridges.RenameSourcesProvider(ctx, from, to, newName); err != nil {
			return err
		}
		return c.bridges.RenameRunsProvider(ctx, from, to)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "Moved %d connection(s) from %s to %s.\n", moved, from, to)
	fmt.Fprintln(w, "Order: stop the server, run this command, change the name in ECONUMO_IMPORT_BRIDGES, start the server.")
	return nil
}

// bridgeDelete removes each source the way Disconnect does, never with one bulk
// DELETE: the per-source delete bumps the revision of every account the source
// imported into, so offline clients drop their stale import badges.
func bridgeDelete(ctx context.Context, c *container, w io.Writer, name string, force bool) error {
	name = strings.TrimSpace(name)
	id, err := bridgeIDOf(name)
	if err != nil {
		return err
	}
	for _, b := range c.cfg.ImportBridges {
		if b.ID == id {
			return fmt.Errorf("%q is still listed in ECONUMO_IMPORT_BRIDGES: remove the entry first", name)
		}
	}
	provider := model.ImportBridgeProvider(id)
	ids, err := c.bridges.ListSourceIDsByProvider(ctx, provider)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%d connection(s) to %s will be deleted: mappings, queue and import history go, imported transactions stay.\n", len(ids), provider)
	fmt.Fprintln(w, "Order: stop the server, remove the entry from ECONUMO_IMPORT_BRIDGES, run this command, start the server.")
	if !force {
		fmt.Fprintln(w, "Run again with --force.")
		return nil
	}
	var deleted int
	err = c.tx.WithTx(ctx, func(ctx context.Context) error {
		ids, err := c.bridges.ListSourceIDsByProvider(ctx, provider)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := c.bridges.DeleteSource(ctx, id); err != nil {
				return err
			}
		}
		deleted = len(ids)
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "Deleted %d connection(s).\n", deleted)
	return nil
}
