package model

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
)

const AppActivityRetention = 90 * 24 * time.Hour

type AppActivityRow struct {
	ID, UserID, ClientID, GrantID vo.Id
	AppName                       string
	Source                        activity.Source
	Subject                       activity.Subject
	Verb                          activity.Verb
	Kind                          activity.Kind
	Outcome                       activity.Outcome
	Count                         int
	ResourceType                  activity.Subject // "" = NULL
	ResourceID                    string           // "" = NULL
	FoldKey                       string           // "" = NULL
	OccurredAt                    time.Time        // UTC, whole seconds
}

// AppActivityName reads only the manifest's name, not the whole manifest: a
// stored manifest that no longer validates still names the app in its history.
func AppActivityName(clientName string, manifest []byte) string {
	var doc struct {
		Name string `json:"name"`
	}
	name := ""
	if json.Unmarshal(manifest, &doc) == nil {
		name = CleanAppText(doc.Name)
	}
	if name == "" {
		name = CleanAppText(clientName)
	}
	if r := []rune(name); len(r) > AppNameMax {
		name = strings.TrimSpace(string(r[:AppNameMax]))
	}
	return name
}

type ActivityDay struct {
	Key        string    // YYYY-MM-DD in the viewer's zone
	Start, End time.Time // UTC, [Start, End)
}

// ActivityDays lists the viewer's n most recent days, newest first. Each day
// ends where the newer one starts, so a day across a DST change lasts 23 or
// 25 hours.
func ActivityDays(now time.Time, loc *time.Location, n int) []ActivityDay {
	y, m, d := now.In(loc).Date()
	days := make([]ActivityDay, n)
	end := dayStart(y, m, d+1, loc)
	for i := range days {
		start := dayStart(y, m, d-i, loc)
		key := time.Date(y, m, d-i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		days[i] = ActivityDay{Key: key, Start: start.UTC(), End: end.UTC()}
		end = start
	}
	return days
}

// dayStart is the first instant whose local date is the given one. Where DST
// starts at midnight (America/Santiago, Asia/Beirut) that midnight does not
// exist and time.Date may land on either side of the gap: after it, it lands
// on the transition itself, which is the day's start; before it, on the
// previous date, and the day starts at the next transition.
func dayStart(y int, m time.Month, d int, loc *time.Location) time.Time {
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	ty, tm, td := t.Date()
	if time.Date(ty, tm, td, 0, 0, 0, 0, time.UTC).Before(time.Date(y, m, d, 0, 0, 0, 0, time.UTC)) {
		_, next := t.ZoneBounds()
		return next
	}
	return t
}

type AppActivityQuery struct {
	UserID    vo.Id
	ClientID  *vo.Id // nil = every client
	NoMatch   bool   // the appId param named no client of the viewer's: return nothing
	Watermark vo.Id
	After     *AppActivityPosition
	Days      []ActivityDay
	Limit     int
}

type AppActivityPosition struct {
	At time.Time
	ID string
}

// AppActivityEntry is one row of the merged list: an individual write, or a
// day's summary of one client's reads of one subject and verb.
type AppActivityEntry struct {
	Kind                activity.Kind
	SortAt              time.Time
	SortID              string
	Day                 string // summaries only
	ClientID            vo.Id
	AppName             string
	Source              activity.Source
	Subject             activity.Subject
	Verb                activity.Verb
	Outcome             activity.Outcome // writes only
	Count               int              // writes: the row's count; summaries: SUM(count)
	OK, Refused, Failed int              // summaries only, SUM(count) per outcome
	ResourceType        activity.Subject
	ResourceID          string
}
