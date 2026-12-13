package repo

import (
	"cmp"
	"context"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const maxActivityID = "ffffffff-ffff-ffff-ffff-ffffffffffff"

// oracleList computes the list in Go from the raw rows, independently of the
// SQL: writes as they are, reads summed per client, subject, verb and viewer
// day at the time and id of their newest row, newest first.
func oracleList(rows []model.AppActivityRow, q model.AppActivityQuery) []model.AppActivityEntry {
	from, to := q.Days[len(q.Days)-1].Start, q.Days[0].End
	groups := map[string]*model.AppActivityEntry{}
	var out []model.AppActivityEntry
	for _, r := range rows {
		if r.UserID != q.UserID || r.ID.String() > q.Watermark.String() || r.OccurredAt.Before(from) || !r.OccurredAt.Before(to) ||
			(q.ClientID != nil && r.ClientID != *q.ClientID) {
			continue
		}
		if r.Kind == activity.KindWrite {
			out = append(out, model.AppActivityEntry{Kind: r.Kind, SortAt: r.OccurredAt, SortID: r.ID.String(), ClientID: r.ClientID,
				AppName: r.AppName, Subject: r.Subject, Verb: r.Verb, Outcome: r.Outcome, Count: r.Count,
				ResourceType: r.ResourceType, ResourceID: r.ResourceID})
			continue
		}
		var day string
		for _, d := range q.Days {
			if !r.OccurredAt.Before(d.Start) && r.OccurredAt.Before(d.End) {
				day = d.Key
			}
		}
		key := strings.Join([]string{r.ClientID.String(), string(r.Subject), string(r.Verb), day}, "|")
		g := groups[key]
		if g == nil {
			g = &model.AppActivityEntry{Kind: r.Kind, Day: day, ClientID: r.ClientID, Subject: r.Subject, Verb: r.Verb}
			groups[key] = g
		}
		if r.OccurredAt.After(g.SortAt) {
			g.SortAt = r.OccurredAt
		}
		if r.ID.String() > g.SortID {
			g.SortID, g.AppName = r.ID.String(), r.AppName
		}
		g.Count += r.Count
		switch r.Outcome {
		case activity.OutcomeOK:
			g.OK += r.Count
		case activity.OutcomeRefused:
			g.Refused += r.Count
		default:
			g.Failed += r.Count
		}
	}
	for _, g := range groups {
		out = append(out, *g)
	}
	if a := q.After; a != nil {
		out = slices.DeleteFunc(out, func(e model.AppActivityEntry) bool {
			return !e.SortAt.Before(a.At) && !(e.SortAt.Equal(a.At) && e.SortID < a.ID)
		})
	}
	slices.SortFunc(out, func(a, b model.AppActivityEntry) int {
		return cmp.Or(b.SortAt.Compare(a.SortAt), strings.Compare(b.SortID, a.SortID))
	})
	return out
}

func entryKeys(es []model.AppActivityEntry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = fmt.Sprintf("%s %s %s %s %s %s/%s %s %d %d/%d/%d %s:%s %s", e.Kind, e.SortAt.UTC().Format(time.DateTime), e.SortID,
			e.Day, e.ClientID, e.Subject, e.Verb, e.Outcome, e.Count, e.OK, e.Refused, e.Failed, e.ResourceType, e.ResourceID, e.AppName)
	}
	return out
}

// Paging through runs of days must list exactly what the oracle lists, from
// any cursor, in zones with 23- and 25-hour days and one without a midnight.
func TestListActivity_DayRunsMatchTheOracle(t *testing.T) {
	db := dbtest.New(t)
	r := NewActivityRepo(db.Engine, db.TX)
	f := fixture.New(t, db)
	for i, c := range []struct {
		zone      string
		now       time.Time
		populated []int // indexes into the 92 days, newest first
	}{
		{"Europe/Berlin", time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC), []int{0, 1, 2, 21, 22, 23, 30, 60, 90, 91}},
		// 2026-09-06 starts at 01:00 there; it is day 25.
		{"America/Santiago", time.Date(2026, 10, 1, 15, 0, 0, 0, time.UTC), []int{0, 3, 24, 25, 26, 50, 91}},
		{"Pacific/Kiritimati", time.Date(2026, 12, 7, 5, 0, 0, 0, time.UTC), []int{0, 1, 7, 8, 45, 89, 91}},
	} {
		t.Run(c.zone, func(t *testing.T) {
			loc, err := time.LoadLocation(c.zone)
			if err != nil {
				t.Fatal(err)
			}
			days := model.ActivityDays(c.now, loc, 92)
			if c.zone == "America/Santiago" && days[25].Key != "2026-09-06" {
				t.Fatalf("day 25 is %s", days[25].Key)
			}
			testDayRuns(t, r, f, i, days, c.populated)
		})
	}
}

func testDayRuns(t *testing.T, r *ActivityRepo, f *fixture.Builder, seed int, days []model.ActivityDay, populated []int) {
	ctx := context.Background()
	user, other := vo.NewId(), vo.NewId()
	f.User(fixture.User{ID: user.String(), Email: fmt.Sprintf("runs%d@example.test", seed)})
	f.User(fixture.User{ID: other.String(), Email: fmt.Sprintf("runs-other%d@example.test", seed)})
	clients := []vo.Id{vo.NewId(), vo.NewId()}
	subjects := []activity.Subject{activity.SubjectTransaction, activity.SubjectAccount, activity.SubjectPayee}
	outcomes := []activity.Outcome{activity.OutcomeOK, activity.OutcomeOK, activity.OutcomeRefused, activity.OutcomeFailed}
	rng := rand.New(rand.NewSource(int64(seed) + 11))

	var times []time.Time
	for _, d := range populated {
		day := days[d]
		span := int64(day.End.Sub(day.Start) / time.Second)
		times = append(times, day.Start, day.Start, day.End.Add(-time.Second))
		for range rng.Intn(7) {
			times = append(times, day.Start.Add(time.Duration(rng.Int63n(span))*time.Second))
		}
		tie := day.Start.Add(time.Duration(rng.Int63n(span)) * time.Second)
		for range rng.Intn(4) + 2 {
			times = append(times, tie)
		}
	}
	oldest, newest := days[len(days)-1].Start, days[0].End
	times = append(times, oldest.Add(-time.Second), oldest.Add(-time.Second), newest, newest.Add(time.Hour))

	ids := make([]vo.Id, len(times))
	for i := range ids {
		ids[i] = vo.NewId()
	}
	rng.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
	var rows []model.AppActivityRow
	for i, at := range times {
		kind, verb := activity.KindRead, activity.VerbRead
		if rng.Intn(3) == 0 {
			kind, verb = activity.KindWrite, activity.VerbChanged
		}
		owner := user
		if rng.Intn(8) == 0 {
			owner = other
		}
		row := model.AppActivityRow{ID: ids[i], UserID: owner, ClientID: clients[rng.Intn(2)], GrantID: clients[0],
			AppName: fmt.Sprintf("n%d", i), Source: activity.SourceApp, Subject: subjects[rng.Intn(3)], Verb: verb, Kind: kind,
			Outcome: outcomes[rng.Intn(len(outcomes))], Count: rng.Intn(3) + 1, OccurredAt: at}
		if kind == activity.KindWrite && rng.Intn(2) == 0 {
			row.ResourceType, row.ResourceID, row.Count = activity.SubjectAccount, vo.NewId().String(), 1
		}
		rows = append(rows, row)
	}
	if err := r.WriteActivity(ctx, rows); err != nil {
		t.Fatal(err)
	}
	sorted := slices.Clone(ids)
	slices.SortFunc(sorted, func(a, b vo.Id) int { return strings.Compare(a.String(), b.String()) })

	for _, wm := range []vo.Id{sorted[len(sorted)-1], sorted[len(sorted)*7/10]} {
		for _, client := range []*vo.Id{nil, &clients[1]} {
			q := model.AppActivityQuery{UserID: user, ClientID: client, Watermark: wm, Days: days}
			want := oracleList(rows, q)
			if len(want) < 10 {
				t.Fatalf("only %d expected entries", len(want))
			}
			n := len(want)
			for _, size := range []int{1, 2, 5, 13, n - 1, n, n + 1} {
				walkPages(t, r, q, size, want)
			}
		}
	}

	q := model.AppActivityQuery{UserID: user, Watermark: sorted[len(sorted)-1], Days: days, Limit: 6}
	var cursors []model.AppActivityPosition
	for _, d := range days {
		cursors = append(cursors,
			model.AppActivityPosition{At: d.Start, ID: maxActivityID},
			model.AppActivityPosition{At: d.End.Add(-time.Second), ID: maxActivityID})
	}
	for _, row := range rows {
		cursors = append(cursors, model.AppActivityPosition{At: row.OccurredAt, ID: row.ID.String()})
	}
	cursors = append(cursors,
		model.AppActivityPosition{At: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), ID: maxActivityID},
		model.AppActivityPosition{At: oldest.Add(-time.Second), ID: maxActivityID})
	for _, at := range cursors {
		q.After = &at
		want := oracleList(rows, q)
		got, err := r.ListActivity(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if w := entryKeys(want[:min(len(want), q.Limit)]); !slices.Equal(entryKeys(got), w) {
			t.Fatalf("cursor %s %s:\n got %v\nwant %v", at.At.Format(time.DateTime), at.ID, entryKeys(got), w)
		}
	}
}

// walkPages pages like the use case: Limit is one more than the page size,
// and a next page exists only when that extra row came back.
func walkPages(t *testing.T, r *ActivityRepo, q model.AppActivityQuery, size int, want []model.AppActivityEntry) {
	t.Helper()
	var got []model.AppActivityEntry
	q.Limit = size + 1
	for range len(want) + 2 {
		out, err := r.ListActivity(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		if len(out) > q.Limit {
			t.Fatalf("size %d: %d rows over the limit", size, len(out))
		}
		if q.After != nil && len(out) == 0 {
			t.Fatalf("size %d: a next cursor led to an empty page", size)
		}
		if len(out) <= size {
			got = append(got, out...)
			if !slices.Equal(entryKeys(got), entryKeys(want)) {
				t.Fatalf("client %v, size %d:\n got %v\nwant %v", q.ClientID, size, entryKeys(got), entryKeys(want))
			}
			return
		}
		got = append(got, out[:size]...)
		last := out[size-1]
		q.After = &model.AppActivityPosition{At: last.SortAt, ID: last.SortID}
	}
	t.Fatalf("size %d: paging did not end", size)
}
