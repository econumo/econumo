// Package cli is the command-line shell for the econumo binary: the operational
// management commands (user, currency, data), named with a `resource:action`
// scheme. The cmd/econumo binary routes a non-flag first argument here, so
// `econumo <resource>:<action>` runs a command.
package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
)

type command struct {
	name    string
	summary string
	run     func(ctx context.Context, c *container, args []string) error
}

func commandList() []command {
	var cs []command
	cs = append(cs, userCommands()...)
	cs = append(cs, currencyCommands()...)
	cs = append(cs, connectionCommands()...)
	cs = append(cs, tokenCommands()...)
	cs = append(cs, dataCommands()...)
	cs = append(cs, migrationCommands()...)
	cs = append(cs, appCommands()...)
	cs = append(cs, iconCommands()...)
	cs = append(cs, bridgeCommands()...)
	return cs
}

// Run dispatches args[0] to a registered command, building the service container
// lazily (only once a real command is matched). It returns the process exit
// code: 0 success, 1 runtime error, 2 usage error.
func Run(args []string) int {
	if len(args) == 0 {
		printUsage(os.Stderr)
		return 2
	}
	name := args[0]
	if name == "help" || name == "-h" || name == "--help" {
		printUsage(os.Stdout)
		return 0
	}

	if name == WebPushKeyCommand {
		return RunWebPushKey(os.Stdout, os.Stderr)
	}

	cmds := index(commandList())
	cmd, ok := cmds[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", name)
		printUsage(os.Stderr)
		return 2
	}

	ctx := context.Background()

	c, err := newContainer(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	defer c.Close()

	logCommandStart(name, args[1:])
	if err := cmd.run(ctx, c, args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

// logCommandStart emits the single DEBUG line marking a command's start. It
// records the command name and the argument COUNT only — never the values,
// which for user:create / user:change-password include the plaintext password
// and email. A secret written to a log cannot be un-written, and DEBUG is a
// persistent .env setting (ECONUMO_LOG_LEVEL=debug), not just a stray -vvv.
func logCommandStart(name string, args []string) {
	slog.Debug("cli: running command", "command", name, "argc", len(args))
}

// index builds a name->command map, panicking on a duplicate name so a wiring
// mistake fails loudly at startup.
func index(cs []command) map[string]command {
	m := make(map[string]command, len(cs))
	for _, c := range cs {
		if _, dup := m[c.name]; dup {
			panic("cli: duplicate command " + c.name)
		}
		m[c.name] = c
	}
	return m
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: econumo <command> [args]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Available commands:")
	WriteCommandList(w)
}

// WriteCommandList writes the registered commands (sorted by name) with one-line
// summaries. Exported so the binary's top-level usage can list the
// resource:action commands alongside its own (serve, healthcheck).
func WriteCommandList(w io.Writer) {
	cs := append(commandList(), command{name: WebPushKeyCommand, summary: webPushKeySummary})
	sort.Slice(cs, func(i, j int) bool { return cs[i].name < cs[j].name })
	for _, c := range cs {
		fmt.Fprintf(w, "  %-40s %s\n", c.name, c.summary)
	}
}

func usageErr(usage string) error {
	return fmt.Errorf("usage: econumo %s", usage)
}

// firstPositional returns the first non-flag, non-empty argument (trimmed), or
// "" if there is none. It lets a command with a single optional positional
// ignore stray leading-dash flags (e.g. -vvv, -q, -n) carried over by habit.
func firstPositional(args []string) string {
	for _, a := range args {
		a = strings.TrimSpace(a)
		if a == "" || strings.HasPrefix(a, "-") {
			continue
		}
		return a
	}
	return ""
}
