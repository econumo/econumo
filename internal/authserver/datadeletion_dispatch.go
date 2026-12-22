package authserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/econumo/econumo/internal/infra/safefetch"
	"github.com/econumo/econumo/internal/model"
)

const (
	DataDeletionEvery         = 30 * time.Second
	dataDeletionLease         = 2 * time.Minute
	dataDeletionTimeout       = 30 * time.Second
	dataDeletionRetention     = 30 * 24 * time.Hour
	dataDeletionBatch         = 10
	dataDeletionWorkers       = 4
	dataDeletionAnswerMax     = 64 << 10
	dataDeletionMaxAttempts   = model.AppDataDeletionMaxAttempts
	dataDeletionRequestType   = "delete-user-data"
	dataDeletionStandardLevel = 1
)

// dataDeletionBackoff is the wait after each failed attempt; the last repeats.
var dataDeletionBackoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 12 * time.Hour}

type dataDeletionRequest struct {
	Econumo  int    `json:"econumo"`
	Type     string `json:"type"`
	Issuer   string `json:"issuer"`
	ClientID string `json:"clientId"`
	Token    string `json:"token"`
}

// DataDeletionDispatcher delivers the stored app data deletion requests: open
// for an operator's app at its registered origin, guarded for every other.
type DataDeletionDispatcher struct {
	svc           *Service
	open, guarded *http.Client
	every         time.Duration
}

// NewDataDeletionDispatcher builds the production clients for a nil one,
// with the policy of the manifest fetch: an operator's app keeps the
// environment's proxy; an address a user gave is guarded, or, while
// ECONUMO_APPS_ALLOW_HTTP is on, unguarded and never proxied. No client
// follows a redirect.
func NewDataDeletionDispatcher(s *Service, open, guarded *http.Client) *DataDeletionDispatcher {
	if open == nil {
		open = safefetch.NewClient(safefetch.Options{Timeout: dataDeletionTimeout, AllowPrivate: true})
	}
	if guarded == nil {
		guarded = safefetch.NewClient(safefetch.Options{Timeout: dataDeletionTimeout, AllowPrivate: s.allowHTTP, NoProxy: true})
	}
	return &DataDeletionDispatcher{svc: s, open: noRedirects(open), guarded: noRedirects(guarded), every: DataDeletionEvery}
}

// StartPolling runs a pass now, then every DataDeletionEvery and on every
// wake, until ctx ends; the returned channel closes once it has stopped. It
// always starts: the age-based cleanup runs while the OAuth server or apps
// are off.
func (d *DataDeletionDispatcher) StartPolling(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.RunOnce(ctx)
		ticker := time.NewTicker(d.every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-d.svc.dataDeletionWake():
			}
			d.RunOnce(ctx)
		}
	}()
	return done
}

// RunOnce purges, then, while the OAuth server and apps are on, sends passes
// of due requests until a pass finds fewer than dataDeletionBatch. No
// transaction spans a send: the app confirms while it is in flight.
func (d *DataDeletionDispatcher) RunOnce(ctx context.Context) {
	s := d.svc
	now := wholeSecond(s.clock.Now())
	// While the OAuth server is off there is no issuer to compare, so only
	// age removes a request.
	n, err := s.repo.PurgeDataDeletions(ctx, now, now.Add(-dataDeletionRetention), s.Issuer())
	switch {
	case err != nil:
		if ctx.Err() == nil {
			slog.Warn("app data deletion purge failed", "err_type", fmt.Sprintf("%T", err))
		}
	case n > 0:
		slog.Warn("app data deletion requests dropped unanswered", "count", n)
	}
	if !s.Enabled() || s.appsDisabled {
		return
	}
	// A burst larger than one pass is drained now, not one pass per tick.
	for ctx.Err() == nil && d.pass(ctx) == dataDeletionBatch {
	}
}

// pass sends up to dataDeletionBatch requests, dataDeletionWorkers at a time,
// and returns how many it claimed. Each worker claims right before its own
// send, so a slow app holds one worker and no lease waits in a queue.
func (d *DataDeletionDispatcher) pass(ctx context.Context) int {
	var budget, sent atomic.Int32
	budget.Store(dataDeletionBatch)
	var wg sync.WaitGroup
	for range dataDeletionWorkers {
		wg.Go(func() {
			for ctx.Err() == nil && budget.Add(-1) >= 0 {
				if !d.attempt(ctx) {
					return
				}
				sent.Add(1)
			}
		})
	}
	wg.Wait()
	return int(sent.Load())
}

// attempt reports whether it claimed a request and the next may follow.
func (d *DataDeletionDispatcher) attempt(ctx context.Context) bool {
	s := d.svc
	token, hash, err := newSecret()
	if err != nil {
		return false
	}
	now := wholeSecond(s.clock.Now())
	row, err := s.repo.ClaimDataDeletion(ctx, now, now.Add(dataDeletionLease), hash)
	if isNotFound(err) {
		return false
	}
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("app data deletion claim failed", "err_type", fmt.Sprintf("%T", err))
		}
		return false
	}
	attrs := []any{"deletion_id", row.ID.String(), "client_id", row.ClientID.String(), "attempt", row.Attempts}
	status, class := d.send(ctx, row, token)
	if ctx.Err() != nil {
		// Shutting down: the lease runs out and the attempt is already counted.
		return false
	}
	if status != 0 {
		attrs = append(attrs, "status", status)
	}
	if class == "" {
		finished, err := s.repo.FinishDataDeletion(ctx, row.ID, hash)
		if err != nil {
			logDataDeletionWriteFailed(ctx, "app data deletion finish failed", row, err)
			return false
		}
		if finished {
			slog.Info("app data deletion delivered", attrs...)
			return true
		}
		slog.Warn("app data deletion answered without a confirmation", attrs...)
	} else {
		slog.Warn("app data deletion attempt failed", append(attrs, "error", class)...)
	}
	// A false from either write below is a stale lease: a newer attempt owns
	// the request now.
	after := wholeSecond(s.clock.Now())
	if row.Attempts >= dataDeletionMaxAttempts {
		gaveUp, err := s.repo.GiveUpDataDeletion(ctx, row.ID, hash)
		if err != nil {
			logDataDeletionWriteFailed(ctx, "app data deletion give-up failed", row, err)
			return false
		}
		if gaveUp {
			slog.Warn("app data deletion given up", attrs...)
		}
		return true
	}
	wait := dataDeletionBackoff[min(row.Attempts-1, len(dataDeletionBackoff)-1)]
	if _, err = s.repo.RescheduleDataDeletion(ctx, row.ID, hash, after.Add(wait), after); err != nil {
		logDataDeletionWriteFailed(ctx, "app data deletion reschedule failed", row, err)
		return false
	}
	return true
}

func logDataDeletionWriteFailed(ctx context.Context, msg string, row *model.AppDataDeletion, err error) {
	if ctx.Err() == nil {
		slog.Warn(msg, "deletion_id", row.ID.String(), "err_type", fmt.Sprintf("%T", err))
	}
}

// send returns the answer's status (0 when none) and, for anything but a
// 2xx, a static error class: an error's own text can hold the URL.
func (d *DataDeletionDispatcher) send(ctx context.Context, row *model.AppDataDeletion, token string) (int, string) {
	c := d.client(ctx, row)
	if c == nil {
		return 0, "blocked_address"
	}
	body, err := json.Marshal(dataDeletionRequest{
		Econumo: dataDeletionStandardLevel, Type: dataDeletionRequestType, Issuer: row.Issuer, ClientID: row.ClientID.String(), Token: token,
	})
	if err != nil {
		return 0, "network"
	}
	ctx, cancel := context.WithTimeout(ctx, dataDeletionTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, row.URL, bytes.NewReader(body))
	if err != nil {
		return 0, "network"
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return 0, deliveryErrorClass(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, dataDeletionAnswerMax))
	if resp.StatusCode/100 != 2 {
		return resp.StatusCode, "status"
	}
	return resp.StatusCode, ""
}

// client is decided at send time: open only while the client exists, is an
// operator's app and still at the row's origin, so a deletion, a move or a
// user app made official never trusts an address the operator did not
// register. nil refuses plain http while ECONUMO_APPS_ALLOW_HTTP is off.
func (d *DataDeletionDispatcher) client(ctx context.Context, row *model.AppDataDeletion) *http.Client {
	c, err := d.svc.repo.GetClient(ctx, row.ClientID)
	if err == nil && c.IsGlobal && c.App != nil && c.App.Origin == row.Origin {
		return d.open
	}
	if u, err := url.Parse(row.URL); err != nil || u.Scheme != "https" && !d.svc.allowHTTP {
		return nil
	}
	return d.guarded
}

func deliveryErrorClass(err error) string {
	var netErr net.Error
	switch {
	case errors.Is(err, safefetch.ErrBlockedAddress):
		return "blocked_address"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	}
	return "network"
}
