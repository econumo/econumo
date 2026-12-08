package repo

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

// Paging through runs of days must list exactly what one query over the
// whole window lists: dense days, long gaps, both kinds, with and without a
// client filter, in Berlin across the DST change.
func TestListActivity_DayRunsMatchTheWholeWindow(t *testing.T) {
	db := dbtest.New(t)
	user := vo.MustParseId("0190c0cc-0000-7000-8000-0000000000e1")
	fixture.New(t, db).User(fixture.User{ID: user.String(), Email: "runs@example.test"})
	r := NewActivityRepo(db.Engine, db.TX)
	ctx := context.Background()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	days := model.ActivityDays(now, loc, 92)
	clients := []vo.Id{vo.MustParseId("0190c0cc-0000-7000-8000-00000000c001"), vo.MustParseId("0190c0cc-0000-7000-8000-00000000c002")}
	subjects := []activity.Subject{activity.SubjectTransaction, activity.SubjectAccount, activity.SubjectPayee}
	rng := rand.New(rand.NewSource(7))

	var times []time.Time
	for _, d := range []int{0, 1, 2, 5, 6, 21, 22, 23, 30, 60, 89, 90, 91} {
		span := days[d].End.Sub(days[d].Start)
		for range rng.Intn(14) + 1 {
			times = append(times, days[d].Start.Add(time.Duration(rng.Int63n(int64(span)))).Truncate(time.Second))
		}
	}
	slices.SortFunc(times, func(a, b time.Time) int { return a.Compare(b) })
	var rows []model.AppActivityRow
	for i, at := range times {
		kind, verb := activity.KindRead, activity.VerbRead
		if rng.Intn(3) == 0 {
			kind, verb = activity.KindWrite, activity.VerbChanged
		}
		rows = append(rows, model.AppActivityRow{
			ID: vo.MustParseId(fmt.Sprintf("0190c0cc-0000-7000-8000-%012x", i+1)), UserID: user, ClientID: clients[rng.Intn(2)],
			GrantID: clients[0], AppName: fmt.Sprintf("n%d", i), Subject: subjects[rng.Intn(3)], Verb: verb, Kind: kind,
			Outcome: activity.OutcomeOK, Count: 1, OccurredAt: at,
		})
	}
	if err := r.WriteActivity(ctx, rows); err != nil {
		t.Fatal(err)
	}
	wm := rows[len(rows)-1].ID

	for _, client := range []*vo.Id{nil, &clients[1]} {
		q := model.AppActivityQuery{UserID: user, ClientID: client, Watermark: wm, Days: days}
		whole := q
		whole.Limit = len(rows) + 1
		want, err := r.listActivityDays(ctx, whole)
		if err != nil {
			t.Fatal(err)
		}
		if len(want) < 20 {
			t.Fatalf("only %d entries", len(want))
		}
		for _, size := range []int{1, 3, 7} {
			var got []model.AppActivityEntry
			page := q
			page.Limit = size + 1
			for range len(rows) + 2 {
				out, err := r.ListActivity(ctx, page)
				if err != nil {
					t.Fatal(err)
				}
				if len(out) <= size {
					got = append(got, out...)
					break
				}
				got = append(got, out[:size]...)
				last := out[size-1]
				page.After = &model.AppActivityPosition{At: last.SortAt, ID: last.SortID}
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("client %v, page size %d:\n got %v\nwant %v", client, size, got, want)
			}
		}
	}
}
