package imports

import (
	"context"
	"crypto/sha256"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	// leaseTime is how long a session keeps its source after its last request.
	leaseTime = time.Minute
	// leaseMemory is how long a bridge may still know a session.
	leaseMemory = 30 * time.Minute
)

type leaseState int

const (
	// leaseNew: the session has the source now and did not have it before.
	leaseNew leaseState = iota
	leaseHeld
	// leaseBusy: another session works with the source.
	leaseBusy
	// leaseLost: the session goes on, but another one had the source since.
	leaseLost
)

// bridgeLeases gives a source to one session at a time, so that two devices do
// not use up one bank token twice. It lives in memory because the server is
// one process; after a restart the revision of the stored connection still
// refuses an outdated copy.
type bridgeLeases struct {
	mu   sync.Mutex
	held map[vo.Id]*bridgeLease
}

type bridgeLease struct {
	session [sha256.Size]byte
	turn    chan struct{}
	users   int
	until   time.Time
	yields  bool
	free    bool
	asked   bool
}

type bridgeTurn struct {
	leases *bridgeLeases
	lease  *bridgeLease
}

// take waits for the session's own earlier request and never for another
// session. first is a request that starts something; the turn is nil for
// leaseBusy and leaseLost.
func (l *bridgeLeases) take(ctx context.Context, source vo.Id, session string, first, interactive bool, now time.Time) (*bridgeTurn, leaseState, error) {
	hash := sha256.Sum256([]byte(session))
	l.mu.Lock()
	for id, old := range l.held {
		if id != source && old.users == 0 && now.Sub(old.until) > leaseMemory {
			delete(l.held, id)
		}
	}
	cur, state := l.held[source], leaseHeld
	switch {
	case cur != nil && cur.session == hash:
	case cur != nil && !first:
		l.mu.Unlock()
		return nil, leaseLost, nil
	case cur != nil && (cur.users > 0 || !(cur.free || now.After(cur.until) || (cur.yields && interactive))):
		l.mu.Unlock()
		return nil, leaseBusy, nil
	default:
		cur, state = &bridgeLease{session: hash, turn: make(chan struct{}, 1)}, leaseNew
		if l.held == nil {
			l.held = map[vo.Id]*bridgeLease{}
		}
		l.held[source] = cur
	}
	cur.users++
	l.mu.Unlock()
	select {
	case cur.turn <- struct{}{}:
		// A session refused before it reached the bridge starts over.
		if !cur.asked {
			state = leaseNew
		}
		return &bridgeTurn{leases: l, lease: cur}, state, nil
	case <-ctx.Done():
		l.mu.Lock()
		cur.users--
		l.mu.Unlock()
		return nil, state, ctx.Err()
	}
}

// release ends the hold of a session that was cancelled.
func (l *bridgeLeases) release(source vo.Id, session string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cur := l.held[source]; cur != nil && cur.session == sha256.Sum256([]byte(session)) {
		cur.free = true
	}
}

// forget is for a source whose connection is over: no session of it goes on.
func (l *bridgeLeases) forget(source vo.Id) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.held, source)
}

// asked notes that the bridge knows the session from now on.
func (t *bridgeTurn) asked() { t.lease.asked = true }

// done ends a request. yields: the session only waits for its user to type;
// free: it has its final answer.
func (t *bridgeTurn) done(now time.Time, yields, free bool) {
	t.leases.mu.Lock()
	t.lease.users--
	t.lease.until, t.lease.yields, t.lease.free = now.Add(leaseTime), yields, free
	t.leases.mu.Unlock()
	<-t.lease.turn
}
