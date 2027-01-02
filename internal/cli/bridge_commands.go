package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/imports/ebridge"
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
	ListEBridges(ctx context.Context) ([]model.EBridge, error)
	UpsertEBridge(ctx context.Context, b model.EBridge, now time.Time) error
	RemoveEBridge(ctx context.Context, id string, now time.Time) (bool, error)
	ListEBridgeConnections(ctx context.Context) ([]importsrepo.BridgeConnections, error)
	ListEBridgeTicketCounts(ctx context.Context) ([]importsrepo.BridgeConnections, error)
}

const minBridgeSecret = 32

const bridgeDeleteUsage = "bridge:delete <name> [--force]"

func bridgeCommands() []command {
	return []command{
		{
			name:    "bridge:add",
			summary: "Add a bridge of the Econumo bridge protocol, or replace its address and secret",
			run: func(ctx context.Context, c *container, args []string) error {
				if len(args) != 2 {
					return usageErr("bridge:add <name> <address>   (the secret is read from standard input)")
				}
				return bridgeAdd(ctx, c, os.Stdin, os.Stdout, args[0], args[1])
			},
		},
		{
			name:    "bridge:remove",
			summary: "Hide a bridge added with bridge:add and end its connections",
			run: func(ctx context.Context, c *container, args []string) error {
				if len(args) != 1 {
					return usageErr("bridge:remove <name>")
				}
				return bridgeRemove(ctx, c, os.Stdout, args[0])
			},
		},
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
	added, err := c.bridges.ListEBridges(ctx)
	if err != nil {
		return err
	}
	connected, err := c.bridges.ListEBridgeConnections(ctx)
	if err != nil {
		return err
	}
	line := func(name, protocol, state string, n int) {
		fmt.Fprintf(w, "%-32s  %-9s  %-14s  %d connection(s)\n", name, protocol, state, n)
	}
	configured := make(map[string]bool, len(c.cfg.ImportBridges))
	for _, b := range c.cfg.ImportBridges {
		configured[b.Provider()] = true
		line(b.Name, "simplefin", "configured", counts[b.Provider()])
	}
	printed := len(c.cfg.ImportBridges)
	for _, s := range stored {
		if configured[s.Provider] {
			continue
		}
		line(strings.TrimPrefix(s.Provider, model.ImportBridgeProviderPrefix), "simplefin", "not configured", s.Count)
		printed++
	}
	var removed []string
	perBridge := map[string]int{}
	for _, s := range connected {
		id, _, ok := model.EBridgeProviderIDs(s.Provider)
		if !ok {
			continue
		}
		if _, seen := perBridge[id]; !seen {
			removed = append(removed, id)
		}
		perBridge[id] += s.Count
	}
	active := make(map[string]bool, len(added))
	for _, b := range added {
		active[b.ID] = true
		line(b.Name, "econumo", "added", perBridge[b.ID])
		printed++
	}
	for _, id := range removed {
		if !active[id] {
			line(id, "econumo", "removed", perBridge[id])
			printed++
		}
	}
	ending, err := c.bridges.ListEBridgeTicketCounts(ctx)
	if err != nil {
		return err
	}
	left := map[string]int{}
	for _, t := range ending {
		if id, _, ok := model.EBridgeProviderIDs(t.Provider); ok {
			left[id] += t.Count
		}
	}
	for _, id := range slices.Sorted(maps.Keys(left)) {
		fmt.Fprintf(w, "%d connection(s) at %s are still to be ended: keep this bridge running.\n", left[id], id)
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

// bridgeAdd saves only what answered: a typo in the address or the secret is
// found here and not by the first user.
func bridgeAdd(ctx context.Context, c *container, in io.Reader, w io.Writer, name, address string) error {
	name = strings.TrimSpace(name)
	id, err := bridgeIDOf(name)
	if err != nil {
		return err
	}
	origin, err := model.ParseBridgeOrigin(address)
	if err != nil {
		return fmt.Errorf("%w: use http(s)://host[:port] without a user, path or query", err)
	}
	fmt.Fprint(w, "Secret (the bridge's BRIDGE_SECRET): ")
	secret, err := readSecret(in)
	fmt.Fprintln(w)
	if err != nil {
		return err
	}
	b := model.EBridge{ID: id, Name: name, Address: origin.BaseURL(), Secret: secret}
	list, err := ebridge.New(nil).Services(ctx, b)
	if err != nil {
		return err
	}
	if list.KeyInvalid {
		return errors.New("the bridge's answer_key is not a valid key")
	}
	if len(list.Services) == 0 {
		return errors.New("the bridge has no usable service")
	}
	for _, s := range list.Services {
		note := ""
		if s.NeedsNewer {
			note = "  (needs a newer Econumo)"
		}
		fmt.Fprintf(w, "%-32s  %s%s\n", s.ID, s.Name, note)
	}
	if list.AnswerKey != "" {
		b.AnswerKeySeen = true
		fmt.Fprintln(w, "Answers are encrypted in the browser: only this bridge can read them.")
	} else {
		if err := refuseLostKey(ctx, c, name, id); err != nil {
			return err
		}
		fmt.Fprintln(w, "Answers are not encrypted: passwords and codes pass through this server on their way to the bridge.")
	}
	if err := c.bridges.UpsertEBridge(ctx, b, c.clk.Now()); err != nil {
		return err
	}
	fmt.Fprintf(w, "Added %s with %d service(s). A running server notices within a minute.\n", name, len(list.Services))
	return nil
}

// refuseLostKey: whoever took the bridge's place would also have no key, so
// readable answers need the operator's word.
func refuseLostKey(ctx context.Context, c *container, name, id string) error {
	added, err := c.bridges.ListEBridges(ctx)
	if err != nil {
		return err
	}
	for _, b := range added {
		if b.ID == id && b.AnswerKeySeen {
			return fmt.Errorf("%s had an answer_key before and offers none now, so nothing was changed. Check the bridge. If it should work without encrypted answers, run bridge:remove %q first and add it again", b.Name, name)
		}
	}
	return nil
}

func readSecret(in io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(in, 4096)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", errors.New("the secret could not be read")
	}
	secret := strings.TrimSpace(line)
	if len(secret) < minBridgeSecret {
		return "", fmt.Errorf("the secret must have at least %d characters", minBridgeSecret)
	}
	for _, r := range secret {
		if r <= ' ' || r > '~' {
			return "", errors.New("the secret may hold only visible ASCII characters")
		}
	}
	return secret, nil
}

func bridgeRemove(ctx context.Context, c *container, w io.Writer, name string) error {
	name = strings.TrimSpace(name)
	id, err := bridgeIDOf(name)
	if err != nil {
		return err
	}
	removed, err := c.bridges.RemoveEBridge(ctx, id, c.clk.Now())
	if err != nil {
		return err
	}
	if !removed {
		return fmt.Errorf("no bridge named %q was added with bridge:add", name)
	}
	fmt.Fprintf(w, "Removed %s. A running server ends its connections within a minute; the users' mappings and history are kept.\n", name)
	fmt.Fprintln(w, "Keep the bridge itself running until bridge:list shows no connection of it that is still to be ended.")
	return nil
}

// refuseNewBridge keeps bridge:rename and bridge:delete to the bridges of
// ECONUMO_IMPORT_BRIDGES, unless such connections exist under the same name.
func refuseNewBridge(ctx context.Context, c *container, name, id string) error {
	old, err := c.bridges.ListSourceIDsByProvider(ctx, model.ImportBridgeProvider(id))
	if err != nil || len(old) > 0 {
		return err
	}
	added, err := c.bridges.ListEBridges(ctx)
	if err != nil {
		return err
	}
	for _, b := range added {
		if b.ID == id {
			return fmt.Errorf("%q was added with bridge:add: use bridge:add to change it and bridge:remove to hide it", name)
		}
	}
	return nil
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
	if err := refuseNewBridge(ctx, c, oldName, oldID); err != nil {
		return err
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
	if err := refuseNewBridge(ctx, c, name, id); err != nil {
		return err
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
