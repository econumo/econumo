package authserver

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
)

type ActivityRecorderOptions struct {
	QueueSize, BatchSize, FoldKeys int
	FlushTimeout, DrainTimeout     time.Duration
}

// ActivityRecorder is the activity log's sink: requests hand it finished
// events without waiting, and one writer stores them in batches outside any
// business transaction. The log is best effort: a full queue, a full fold map
// or a spent write budget loses entries, and the request never waits.
type ActivityRecorder struct {
	repo  ActivityRepository
	clk   port.Clock
	opts  ActivityRecorderOptions
	queue chan queuedActivity
	wake  chan struct{}

	foldMu sync.Mutex
	folds  map[string]foldedActivity

	dropMu   sync.Mutex
	dropped  int
	warned   bool
	warnedAt time.Time

	failMu       sync.Mutex
	failedRows   int
	failWarned   bool
	failWarnedAt time.Time

	flushMu   sync.Mutex
	heldFolds []model.AppActivityRow
}

type queuedActivity struct {
	ev activity.Event
	at time.Time
}

type foldedActivity struct {
	row   model.AppActivityRow
	count int
}

func NewActivityRecorder(repo ActivityRepository, clk port.Clock, opts ActivityRecorderOptions) *ActivityRecorder {
	if opts.QueueSize <= 0 {
		opts.QueueSize = 4096
	}
	if opts.BatchSize <= 0 {
		opts.BatchSize = 200
	}
	if opts.FoldKeys <= 0 {
		opts.FoldKeys = 1024
	}
	if opts.FlushTimeout <= 0 {
		opts.FlushTimeout = 5 * time.Second
	}
	if opts.DrainTimeout <= 0 {
		opts.DrainTimeout = 5 * time.Second
	}
	return &ActivityRecorder{
		repo:  repo,
		clk:   clk,
		opts:  opts,
		queue: make(chan queuedActivity, opts.QueueSize),
		wake:  make(chan struct{}, 1),
		folds: map[string]foldedActivity{},
	}
}

// Record never blocks and does no I/O: on SQLite the writer and a request
// share one connection, so a request holding a transaction must never wait
// for the writer.
func (r *ActivityRecorder) Record(ev activity.Event) {
	if ev.UserID.IsZero() {
		return
	}
	at := r.clk.Now().UTC().Truncate(time.Second)
	if ev.Folded {
		if !r.fold(ceilingFold(ev, at)) {
			r.drop(1, at)
			return
		}
	} else {
		select {
		case r.queue <- queuedActivity{ev: ev, at: at}:
		default:
			r.drop(1, at)
			return
		}
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func eventRow(ev activity.Event, at time.Time) model.AppActivityRow {
	return model.AppActivityRow{
		UserID: ev.UserID, ClientID: ev.ClientID, GrantID: ev.GrantID, AppName: ev.AppName, Source: sourceOf(ev.Attribution),
		Subject: ev.Subject, Verb: ev.Verb, Kind: ev.Kind, Outcome: ev.Outcome, Count: 1,
		ResourceType: ev.ResourceType, ResourceID: ev.ResourceID, OccurredAt: at,
	}
}

// ceilingFold is one row per grant and minute, whatever the refused request
// was: past the ceiling only the volume is worth keeping.
func ceilingFold(ev activity.Event, at time.Time) model.AppActivityRow {
	minute := at.Truncate(time.Minute)
	g := activity.Generic(activity.KindRead)
	row := eventRow(ev, minute)
	row.Subject, row.Verb, row.Kind, row.Outcome = g.Subject, g.Verb, g.Kind, activity.OutcomeRefused
	row.ResourceType, row.ResourceID = "", ""
	row.FoldKey = ev.GrantID.String() + "@" + minute.Format("2006-01-02 15:04")
	return row
}

// repeatKey names everything a row shows but the caller's display name, per
// minute: repeats of a request that names no resource add nothing but their
// number, so they share one row, which keeps the first one's time.
func repeatKey(row model.AppActivityRow) string {
	return strings.Join([]string{
		"r", row.UserID.String(), string(row.Source), row.ClientID.String(), row.GrantID.String(),
		string(row.Subject), string(row.Verb), string(row.Kind), string(row.Outcome), row.OccurredAt.Format("2006-01-02 15:04"),
	}, "|")
}

func (r *ActivityRecorder) fold(row model.AppActivityRow) bool {
	r.foldMu.Lock()
	defer r.foldMu.Unlock()
	if f, ok := r.folds[row.FoldKey]; ok {
		f.count++
		r.folds[row.FoldKey] = f
		return true
	}
	if len(r.folds) >= r.opts.FoldKeys {
		return false
	}
	r.folds[row.FoldKey] = foldedActivity{row: row, count: 1}
	return true
}

func (r *ActivityRecorder) drop(n int, now time.Time) {
	r.dropMu.Lock()
	r.dropped += n
	r.dropMu.Unlock()
	r.warnDropped(now)
}

func (r *ActivityRecorder) warnDropped(now time.Time) {
	r.dropMu.Lock()
	n := r.dropped
	due := n > 0 && (!r.warned || now.Sub(r.warnedAt) >= time.Minute)
	if due {
		r.dropped, r.warned, r.warnedAt = 0, true, now
	}
	r.dropMu.Unlock()
	if due {
		slog.Warn("app activity dropped", "dropped", n)
	}
}

// DrainTimeout is the longest the writer keeps writing once Start's context ends.
func (r *ActivityRecorder) DrainTimeout() time.Duration { return r.opts.DrainTimeout }

// Start runs the writer until ctx ends, then drains what is left. Every write
// derives from one context that ends DrainTimeout after ctx does, so a write
// in flight at shutdown and the drain together never outlast that budget.
func (r *ActivityRecorder) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	life, endLife := context.WithCancel(context.Background())
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(r.opts.DrainTimeout, endLife) })
	go func() {
		defer close(done)
		defer endLife()
		defer stop()
		for {
			select {
			case <-ctx.Done():
				r.flushAll(life)
				return
			case <-r.wake:
				r.flushAll(life)
			}
		}
	}()
	return done
}

// Flush writes everything queued and folded now. Rows that fail or outlast
// the write budget are counted as dropped; only ctx's own error is returned.
func (r *ActivityRecorder) Flush(ctx context.Context) error {
	r.flushAll(ctx)
	return ctx.Err()
}

func (r *ActivityRecorder) flushAll(parent context.Context) {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	for {
		if parent.Err() != nil {
			r.discardPending()
			break
		}
		rows := r.takeBatch()
		if len(rows) == 0 {
			break
		}
		r.writeBatch(parent, rows)
	}
	r.warnDropped(r.clk.Now().UTC())
}

// takeBatch returns at most BatchSize rows. Folded rows that did not fit wait
// in heldFolds and lead the next batch, so a busy queue never starves them.
// Queued repeats naming no resource merge into their first row of the batch;
// across batches the fold key's upsert merges them.
func (r *ActivityRecorder) takeBatch() []model.AppActivityRow {
	rows := r.takeHeldFolds(r.opts.BatchSize)
	repeats := map[string]int{}
take:
	for len(rows) < r.opts.BatchSize {
		select {
		case q := <-r.queue:
			row := eventRow(q.ev, q.at)
			if row.ResourceID == "" {
				row.FoldKey = repeatKey(row)
				if i, ok := repeats[row.FoldKey]; ok {
					rows[i].Count++
					continue
				}
				repeats[row.FoldKey] = len(rows)
			}
			rows = append(rows, row)
		default:
			break take
		}
	}
	if len(r.heldFolds) == 0 && len(rows) < r.opts.BatchSize {
		r.heldFolds = foldRows(r.swapFolds())
		rows = append(rows, r.takeHeldFolds(r.opts.BatchSize-len(rows))...)
	}
	for i := range rows {
		rows[i].ID = vo.NewId()
	}
	return rows
}

func (r *ActivityRecorder) takeHeldFolds(limit int) []model.AppActivityRow {
	n := min(limit, len(r.heldFolds))
	if n == 0 {
		return nil
	}
	rows := slices.Clone(r.heldFolds[:n])
	r.heldFolds = r.heldFolds[n:]
	return rows
}

// sourceOf reads an attribution without a source as an app's: only the auth
// middleware attributes personal tokens, and it always says so.
func sourceOf(a activity.Attribution) activity.Source {
	if a.Source == activity.SourceToken {
		return activity.SourceToken
	}
	return activity.SourceApp
}

func foldRows(folds map[string]foldedActivity) []model.AppActivityRow {
	keys := make([]string, 0, len(folds))
	for k := range folds {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	rows := make([]model.AppActivityRow, 0, len(keys))
	for _, k := range keys {
		f := folds[k]
		row := f.row
		row.Count = f.count
		rows = append(rows, row)
	}
	return rows
}

func (r *ActivityRecorder) swapFolds() map[string]foldedActivity {
	r.foldMu.Lock()
	defer r.foldMu.Unlock()
	if len(r.folds) == 0 {
		return nil
	}
	folds := r.folds
	r.folds = map[string]foldedActivity{}
	return folds
}

func (r *ActivityRecorder) discardPending() {
	n := 0
drain:
	for {
		select {
		case <-r.queue:
			n++
		default:
			break drain
		}
	}
	for _, f := range r.swapFolds() {
		n += f.count
	}
	for _, row := range r.heldFolds {
		n += row.Count
	}
	r.heldFolds = nil
	if n > 0 {
		r.dropMu.Lock()
		r.dropped += n
		r.dropMu.Unlock()
	}
}

// writeBatch writes rows in one transaction; when that fails (on PostgreSQL a
// user deleted while the statement runs breaks it on the foreign key) it
// retries row by row so only the failing rows are lost. One budget covers both.
func (r *ActivityRecorder) writeBatch(parent context.Context, rows []model.AppActivityRow) {
	ctx, cancel := context.WithTimeout(parent, r.opts.FlushTimeout)
	defer cancel()
	err := r.repo.WriteActivity(ctx, rows)
	if err == nil {
		return
	}
	r.warnWriteFailed(err, len(rows))
	lost := 0
	for i, row := range rows {
		if ctx.Err() != nil {
			for _, rest := range rows[i:] {
				lost += rest.Count
			}
			break
		}
		if err := r.repo.WriteActivityRow(ctx, row); err != nil {
			lost += row.Count
		}
	}
	if lost > 0 {
		r.dropMu.Lock()
		r.dropped += lost
		r.dropMu.Unlock()
	}
}

// warnWriteFailed logs at most once a minute, so an outage under traffic does
// not log per flush; rows of the failures in between are added up.
func (r *ActivityRecorder) warnWriteFailed(err error, rows int) {
	now := r.clk.Now().UTC()
	r.failMu.Lock()
	r.failedRows += rows
	n := r.failedRows
	due := !r.failWarned || now.Sub(r.failWarnedAt) >= time.Minute
	if due {
		r.failedRows, r.failWarned, r.failWarnedAt = 0, true, now
	}
	r.failMu.Unlock()
	if due {
		slog.Warn("app activity write failed", "err_type", fmt.Sprintf("%T", err), "rows", n)
	}
}
