//go:build enginecompare

package migrations_test

import (
	"testing"

	"github.com/econumo/econumo/internal/test/dbtest"
)

func TestMigration20261215Pgsql_Upgrade(t *testing.T) {
	checkReminderUpgrade(t, dbtest.NewPostgresAt(t, reminderMigrationPrev))
}

func TestMigration20261215Pgsql_Fresh(t *testing.T) {
	checkReminderFresh(t, dbtest.NewPostgresAt, dbtest.NewPostgres)
}

func TestMigration20261215Pgsql_ShapeCheck(t *testing.T) {
	checkReminderShape(t, dbtest.NewPostgres(t))
}
