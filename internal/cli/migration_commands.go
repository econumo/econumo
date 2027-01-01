package cli

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
	"github.com/econumo/econumo/internal/infra/txorder"
)

// migrationCommands are data migrations the boot runner invokes as command
// steps (internal/infra/storage/migrations/commands.go). Every one must be
// idempotent — the runner records the version only after success, and an
// operator may re-run them by hand.
func migrationCommands() []command {
	return []command{
		{
			name:    "migration:zero-deleted-accounts",
			summary: "write a 'Balance adjustment (account deleted)' correction so every deleted account's balance is zero (idempotent)",
			run: func(ctx context.Context, c *container, args []string) error {
				n, err := c.account.ZeroDeletedAccounts(ctx)
				if err != nil {
					return err
				}
				fmt.Printf("zeroed %d account(s)\n", n)
				return nil
			},
		},
		{
			name:    "migration:seed-analytics-option",
			summary: "write the per-user analytics preference for users that have none, seeded from ECONUMO_ANALYTICS (idempotent)",
			run: func(ctx context.Context, c *container, args []string) error {
				n, err := c.user.SeedAnalyticsOption(ctx, c.cfg.Analytics)
				if err != nil {
					return err
				}
				fmt.Printf("seeded %d analytics preference(s)\n", n)
				return nil
			},
		},
		{
			name:    "migration:materialize-app-preinstalls",
			summary: "turn each app:preinstall approval into approved installs for the users it covered, then clear it (idempotent)",
			run: func(ctx context.Context, c *container, args []string) error {
				n, err := c.apps.MaterializePreinstalls(ctx)
				if err != nil {
					return err
				}
				fmt.Printf("installed %d app(s) for users\n", n)
				return nil
			},
		},
		{
			name:    "migration:place-apps",
			summary: "give every installed app without one a place in its user's folders, in the saved launcher order (idempotent)",
			run: func(ctx context.Context, c *container, args []string) error {
				n, err := c.apps.PlaceInstalledApps(ctx)
				if err != nil {
					return err
				}
				fmt.Printf("placed %d app(s) for users\n", n)
				return nil
			},
		},
		{
			name:    "migration:seed-lifetime-inactivity",
			summary: "give lifetime accounts (full access, no end date) without an inactivity period 36 months (idempotent)",
			run: func(ctx context.Context, c *container, args []string) error {
				n, err := c.user.SeedLifetimeInactivity(ctx)
				if err != nil {
					return err
				}
				fmt.Printf("seeded %d inactivity period(s)\n", n)
				return nil
			},
		},
		{
			name:    "migration:normalize-emails",
			summary: "rewrite stored addresses to their normalized form; one that would collide keeps its spelling and is logged (idempotent)",
			run: func(ctx context.Context, c *container, args []string) error {
				n, err := c.user.NormalizeEmails(ctx)
				if err != nil {
					return err
				}
				fmt.Printf("normalized %d address(es)\n", n)
				return nil
			},
		},
		{
			name:    "migration:seed-transaction-sort-keys",
			summary: "give every transaction without one a sort key on each account side, in the order lists showed before keys existed (idempotent)",
			run: func(ctx context.Context, c *container, args []string) error {
				n, err := txorder.New(c.cfg.DatabaseDriver, backend.NewTxManager(c.db)).SeedMissing(ctx)
				if err != nil {
					return err
				}
				fmt.Printf("placed the transactions of %d account(s)\n", n)
				return nil
			},
		},
		{
			name:    "migration:normalize-sqlite-datetimes",
			summary: "rewrite SQLite datetimes stored as Go time.Time.String() text to 'Y-m-d H:i:s' UTC (idempotent; no-op on PostgreSQL)",
			run: func(ctx context.Context, c *container, args []string) error {
				if c.cfg.DatabaseDriver != sqlite.Name {
					fmt.Printf("nothing to normalize on %s\n", c.cfg.DatabaseDriver)
					return nil
				}
				report, err := sqlite.NormalizeDatetimes(ctx, c.db)
				if err != nil {
					return err
				}
				fmt.Printf("normalized %d datetime value(s) across %d column(s); left %d unparseable value(s) unchanged\n",
					report.Rewritten, report.Columns, report.Unparseable)
				return nil
			},
		},
		{
			name:    "migration:copy-access-tokens",
			summary: "copy access_tokens into access_tokens_new, step 2 of the access_tokens repair (idempotent; no-op on PostgreSQL)",
			run: func(ctx context.Context, c *container, args []string) error {
				if c.cfg.DatabaseDriver != sqlite.Name {
					fmt.Printf("nothing to copy on %s\n", c.cfg.DatabaseDriver)
					return nil
				}
				copied, pending, err := sqlite.CopyAccessTokens(ctx, c.db)
				if err != nil {
					return err
				}
				if !pending {
					fmt.Println("no access_tokens_new to fill: the repair has not started or is already complete")
					return nil
				}
				fmt.Printf("copied %d access_tokens row(s)\n", copied)
				return nil
			},
		},
	}
}

// MigrationCommandRunner adapts the CLI registry to migrate.CommandRunner for
// the composition root (serve, data:import-sqlite). The container is built on
// first use over the caller's db and is never closed here.
func MigrationCommandRunner(cfg config.Config, db *sql.DB) migrate.CommandRunner {
	var c *container
	cmds := index(migrationCommands())
	return func(ctx context.Context, name string) error {
		if !strings.HasPrefix(name, "migration:") {
			return fmt.Errorf("cli: %q is not a migration command", name)
		}
		cmd, ok := cmds[name]
		if !ok {
			return fmt.Errorf("cli: unknown migration command %q", name)
		}
		if c == nil {
			c = newContainerFor(cfg, db)
		}
		logCommandStart(name, nil)
		return cmd.run(ctx, c, nil)
	}
}
