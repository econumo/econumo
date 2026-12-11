package repo

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
)

// ListActivity is hand-built per engine (like budget's read.go): the day
// list is a VALUES table of variable length. Every value is bound. Writes are
// listed one by one, reads summed per client, subject, verb and viewer day;
// the keyset applies after that aggregation, and only the page's rows join
// back for the app name and source (a summary's are those of its newest row).
//
// Summing a heavy user's whole 92-day window costs seconds on SQLite, so the
// query runs over runs of whole days that end 1, 2, 4, 8 ... days back from
// the cursor's day (lengths 1, 1, 2, 4, 8, 16, 32 and the remaining 28, at
// most 8 statements), until the page is full. That is exact: every
// entry's sort_at lies inside its own day, so a run yields the same entries
// as the full window for its days, and every entry of an older run sorts
// below every entry of a newer one. Only the first run, which holds the
// cursor's day, needs the keyset; each day is summed at most once.
func (r *ActivityRepo) ListActivity(ctx context.Context, q model.AppActivityQuery) ([]model.AppActivityEntry, error) {
	if q.NoMatch || len(q.Days) == 0 || q.Limit <= 0 {
		return nil, nil
	}
	days, first := q.Days, 0
	if q.After != nil {
		for first < len(days) && days[first].Start.After(q.After.At) {
			first++
		}
		if first == len(days) {
			return nil, nil
		}
	}
	var out []model.AppActivityEntry
	for start, n := first, 1; ; n *= 2 {
		end := min(first+n, len(days))
		run := q
		run.Days, run.Limit = days[start:end], q.Limit-len(out)
		if start > first {
			run.After = nil
		}
		got, err := r.listActivityDays(ctx, run)
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
		if len(out) >= q.Limit || end == len(days) {
			return out, nil
		}
		start = end
	}
}

func (r *ActivityRepo) listActivityDays(ctx context.Context, q model.AppActivityQuery) ([]model.AppActivityEntry, error) {
	query, args := r.listActivitySQL(q)
	rows, err := r.db(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.AppActivityEntry
	for rows.Next() {
		var (
			e                           model.AppActivityEntry
			kind, subject, verb, result string
			source                      string
			clientID                    string
			sortAt                      any
			total, ok, refused, failed  int64
			resType, resID              sql.NullString
		)
		if err := rows.Scan(&kind, &e.SortID, &sortAt, &e.Day, &clientID, &subject, &verb, &result, &total,
			&ok, &refused, &failed, &resType, &resID, &e.AppName, &source); err != nil {
			return nil, err
		}
		if e.SortAt, err = scanActivityTime(sortAt); err != nil {
			return nil, err
		}
		if e.ClientID, err = vo.ParseId(clientID); err != nil {
			return nil, err
		}
		e.Kind, e.Subject, e.Verb, e.Outcome = activity.Kind(kind), activity.Subject(subject), activity.Verb(verb), activity.Outcome(result)
		e.Source = activity.Source(source)
		e.Count, e.OK, e.Refused, e.Failed = int(total), int(ok), int(refused), int(failed)
		e.ResourceType, e.ResourceID = activity.Subject(resType.String), resID.String
		out = append(out, e)
	}
	return out, rows.Err()
}

// scanActivityTime takes SQLite's MAX(occurred_at), which loses the column
// type and comes back as text, as well as a typed timestamp.
func scanActivityTime(v any) (time.Time, error) {
	switch t := v.(type) {
	case time.Time:
		return t.UTC(), nil
	case string:
		return time.ParseInLocation(time.DateTime, t, time.UTC)
	case []byte:
		return time.ParseInLocation(time.DateTime, string(t), time.UTC)
	}
	return time.Time{}, fmt.Errorf("authserverrepo: unexpected activity time %T", v)
}

func (r *ActivityRepo) listActivitySQL(q model.AppActivityQuery) (string, []any) {
	var args []any
	bind := func(v any, pgCast string) string {
		args = append(args, v)
		if !r.pg {
			return "?"
		}
		return fmt.Sprintf("$%d%s", len(args), pgCast)
	}
	at := func(t time.Time) string { return bind(t.UTC().Format(time.DateTime), "::timestamp") }
	id := func(s string) string { return bind(s, "::uuid") }

	days := make([]string, len(q.Days))
	for i, d := range q.Days {
		days[i] = "(" + bind(d.Key, "::text") + ", " + at(d.Start) + ", " + at(d.End) + ")"
	}
	from, to := q.Days[len(q.Days)-1].Start, q.Days[0].End
	scope := func() string {
		s := "a.user_id = " + id(q.UserID.String()) + " AND a.id <= " + id(q.Watermark.String()) +
			" AND a.occurred_at >= " + at(from) + " AND a.occurred_at < " + at(to)
		if q.ClientID != nil {
			s += " AND a.client_id = " + id(q.ClientID.String())
		}
		return s
	}
	// PostgreSQL has no max(uuid); the text maximum under "C" is the uuid's.
	readID := "MAX(a.id)"
	if r.pg {
		readID = `MAX(a.id::text COLLATE "C")::uuid`
	}

	var sb strings.Builder
	sb.WriteString("WITH days(day, starts_at, ends_at) AS (VALUES " + strings.Join(days, ", ") + "),\n")
	sb.WriteString(`entries AS (
  SELECT 'write' AS kind, a.id AS sort_id, a.occurred_at AS sort_at, '' AS day, a.client_id, a.subject, a.verb,
         a.outcome, a.count AS total, 0 AS ok_count, 0 AS refused_count, 0 AS failed_count, a.resource_type, a.resource_id
  FROM app_activity a
  WHERE ` + scope() + ` AND a.kind = 'write'
  UNION ALL
  SELECT 'read', ` + readID + `, MAX(a.occurred_at), d.day, a.client_id, a.subject, a.verb, '', SUM(a.count),
         SUM(CASE WHEN a.outcome = 'ok' THEN a.count ELSE 0 END),
         SUM(CASE WHEN a.outcome = 'refused' THEN a.count ELSE 0 END),
         SUM(CASE WHEN a.outcome = 'failed' THEN a.count ELSE 0 END), NULL, NULL
  FROM app_activity a JOIN days d ON a.occurred_at >= d.starts_at AND a.occurred_at < d.ends_at
  WHERE ` + scope() + ` AND a.kind = 'read'
  GROUP BY a.client_id, a.subject, a.verb, d.day
),
page AS (
  SELECT * FROM entries e
`)
	if q.After != nil {
		sb.WriteString("  WHERE e.sort_at < " + at(q.After.At) + " OR (e.sort_at = " + at(q.After.At) + " AND e.sort_id < " + id(q.After.ID) + ")\n")
	}
	sb.WriteString("  ORDER BY e.sort_at DESC, e.sort_id DESC\n  LIMIT " + bind(q.Limit, "") + "\n)\n")
	sb.WriteString(`SELECT p.kind, p.sort_id, p.sort_at, p.day, p.client_id, p.subject, p.verb, p.outcome, p.total,
       p.ok_count, p.refused_count, p.failed_count, p.resource_type, p.resource_id, x.app_name, x.source
FROM page p JOIN app_activity x ON x.id = p.sort_id AND x.user_id = ` + id(q.UserID.String()) + `
ORDER BY p.sort_at DESC, p.sort_id DESC`)
	return sb.String(), args
}
