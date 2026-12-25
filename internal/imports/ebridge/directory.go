package ebridge

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/model"
)

const (
	tableAge = time.Minute
	listAge  = 5 * time.Minute
	keepList = time.Hour
	// retryAge spaces out the tries at a bridge that does not answer.
	retryAge = 30 * time.Second
	// refreshAge: a list this new is not asked for again.
	refreshAge  = 5 * time.Second
	defaultWait = 3 * time.Second
)

type Store interface {
	ListEBridges(ctx context.Context) ([]model.EBridge, error)
	MarkEBridgeAnswerKeySeen(ctx context.Context, id string) error
	GetEBridge(ctx context.Context, id string) (*model.EBridge, error)
}

// Directory knows the services of every added bridge. It holds no lock while
// it reads the table or a bridge: a caller may be inside a database
// transaction, and on SQLite there is only one connection to wait for.
type Directory struct {
	store  Store
	client *Client
	now    func() time.Time
	wait   time.Duration

	mu     sync.Mutex
	readAt time.Time
	order  []string
	known  map[string]*known
}

type known struct {
	bridge   model.EBridge
	stored   bool // the table knows that the bridge had a key
	list     ServiceList
	services map[string]int
	listAt   time.Time
	triedAt  time.Time
	reading  chan struct{} // closed when the read in flight ends
}

var _ imports.EBridges = (*Directory)(nil)

func NewDirectory(store Store, client *Client, now func() time.Time) *Directory {
	return &Directory{store: store, client: client, now: now, wait: defaultWait, known: map[string]*known{}}
}

func (d *Directory) readTable(ctx context.Context) {
	d.mu.Lock()
	now := d.now()
	fresh := !d.readAt.IsZero() && now.Sub(d.readAt) < tableAge
	d.mu.Unlock()
	if fresh {
		return
	}
	bridges, err := d.store.ListEBridges(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.WarnContext(ctx, "import bridges could not be read", "error", err)
		}
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.readAt = now
	next := make(map[string]*known, len(bridges))
	d.order = d.order[:0]
	for _, b := range bridges {
		k := d.known[b.ID]
		if k == nil || k.bridge.Address != b.Address || k.bridge.Secret != b.Secret || !k.bridge.UpdatedAt.Equal(b.UpdatedAt) {
			k = &known{}
		}
		// What this process saw counts even while the table could not take it.
		k.stored = k.stored || b.AnswerKeySeen
		b.AnswerKeySeen = b.AnswerKeySeen || k.bridge.AnswerKeySeen
		k.bridge = b
		next[b.ID] = k
		d.order = append(d.order, b.ID)
	}
	d.known = next
}

// startRead begins at most one read of a bridge's list and returns the
// channel that ends with it, nil when none is needed. d.mu is held.
func (d *Directory) startRead(k *known, maxAge, retry time.Duration) <-chan struct{} {
	if k.reading != nil {
		return k.reading
	}
	now := d.now()
	if (!k.listAt.IsZero() && now.Sub(k.listAt) < maxAge) || (!k.triedAt.IsZero() && now.Sub(k.triedAt) < retry) {
		return nil
	}
	done := make(chan struct{})
	k.reading, k.triedAt = done, now
	go d.read(k, k.bridge, done)
	return done
}

// read has its own time limit and not the caller's context: others wait for
// the same list.
func (d *Directory) read(k *known, b model.EBridge, done chan struct{}) {
	ctx := context.Background()
	list, err := d.client.Services(ctx, b)
	d.mu.Lock()
	k.reading = nil
	mark := false
	if err == nil {
		k.list, k.listAt = list, d.now()
		k.services = make(map[string]int, len(list.Services))
		for i, s := range list.Services {
			k.services[s.ID] = i
		}
		k.bridge.AnswerKeySeen = k.bridge.AnswerKeySeen || list.AnswerKey != ""
		mark = k.bridge.AnswerKeySeen && !k.stored
	}
	d.mu.Unlock()
	close(done)
	if err != nil {
		slog.Warn("import bridge services could not be read", "bridge", b.ID, "error", err)
	}
	if mark {
		if err := d.store.MarkEBridgeAnswerKeySeen(ctx, b.ID); err != nil {
			// Tried again after the next read of the list.
			slog.Error("import bridge key could not be remembered", "bridge", b.ID, "error", err)
			return
		}
		d.mu.Lock()
		k.stored = true
		d.mu.Unlock()
	}
}

func (d *Directory) await(ctx context.Context, reads []<-chan struct{}) {
	if len(reads) == 0 {
		return
	}
	timer := time.NewTimer(d.wait)
	defer timer.Stop()
	for _, r := range reads {
		select {
		case <-r:
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

// ready: the list may be used. d.mu is held.
func (d *Directory) ready(k *known) bool {
	return !k.listAt.IsZero() && d.now().Sub(k.listAt) < keepList
}

func (d *Directory) target(k *known, s model.EBridgeService, ready bool) imports.EBridgeTarget {
	return imports.EBridgeTarget{
		Bridge: k.bridge, Service: s, Ready: ready, AnswerKey: k.list.AnswerKey,
		KeyMissing: k.list.KeyInvalid || (k.bridge.AnswerKeySeen && k.list.AnswerKey == ""),
	}
}

func (d *Directory) Find(ctx context.Context, provider string) (imports.EBridgeTarget, bool) {
	return d.lookup(ctx, provider, false)
}

func (d *Directory) Get(ctx context.Context, provider string) (imports.EBridgeTarget, bool) {
	return d.lookup(ctx, provider, true)
}

func (d *Directory) lookup(ctx context.Context, provider string, wait bool) (imports.EBridgeTarget, bool) {
	bridgeID, serviceID, ok := model.EBridgeProviderIDs(provider)
	if !ok {
		return imports.EBridgeTarget{}, false
	}
	d.readTable(ctx)
	d.mu.Lock()
	k := d.known[bridgeID]
	if k == nil {
		d.mu.Unlock()
		return imports.EBridgeTarget{}, false
	}
	read := d.startRead(k, listAge, retryAge)
	usable := d.ready(k)
	d.mu.Unlock()
	if wait && read != nil && !usable {
		d.await(ctx, []<-chan struct{}{read})
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.ready(k) {
		return d.target(k, model.EBridgeService{ID: serviceID}, false), true
	}
	i, ok := k.services[serviceID]
	if !ok {
		return imports.EBridgeTarget{}, false
	}
	return d.target(k, k.list.Services[i], true), true
}

func (d *Directory) All(ctx context.Context) []imports.EBridgeTarget {
	d.readTable(ctx)
	d.mu.Lock()
	var reads []<-chan struct{}
	for _, id := range d.order {
		k := d.known[id]
		if read := d.startRead(k, listAge, retryAge); read != nil && !d.ready(k) {
			reads = append(reads, read)
		}
	}
	d.mu.Unlock()
	d.await(ctx, reads)
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []imports.EBridgeTarget
	for _, id := range d.order {
		k := d.known[id]
		if k == nil || !d.ready(k) {
			continue
		}
		for _, s := range k.list.Services {
			out = append(out, d.target(k, s, true))
		}
	}
	return out
}

func (d *Directory) Refresh(ctx context.Context, bridgeID string) {
	d.readTable(ctx)
	d.mu.Lock()
	k := d.known[bridgeID]
	var read <-chan struct{}
	if k != nil {
		read = d.startRead(k, refreshAge, 0)
	}
	d.mu.Unlock()
	if read != nil {
		d.await(ctx, []<-chan struct{}{read})
	}
}

func (d *Directory) Call(ctx context.Context, t imports.EBridgeTarget, r imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
	keyed := t.AnswerKey != "" || t.KeyMissing || t.Bridge.AnswerKeySeen
	if (r.Answers != nil && keyed) || (r.AnswersSealed != "" && t.AnswerKey == "") {
		return noAnswer("the answers were not encrypted for the bridge's current key"), nil
	}
	r.Service = t.Service.ID
	a, err := d.client.Call(ctx, t.Bridge, r)
	if err != nil {
		return a, err
	}
	if t.KeyMissing && a.Ask != nil && (len(a.Ask.Fields) > 0 || a.Ask.OK || a.Ask.Link != nil) {
		return imports.EBridgeAnswer{Error: model.EBridgeErrorTryLater, Connection: a.Connection, Ticket: a.Ticket, Problem: "the bridge lost its answer_key and asks a question"}, nil
	}
	return a, nil
}

func (d *Directory) Cancel(ctx context.Context, t imports.EBridgeTarget, connectionID, session string) {
	d.client.Cancel(ctx, t.Bridge, t.Service.ID, connectionID, session)
}

// Disconnect reads the bridge from the table: a removed one is in no list and
// still has to hear about its connections.
func (d *Directory) Disconnect(ctx context.Context, provider, connectionID, ticket string) error {
	bridgeID, serviceID, ok := model.EBridgeProviderIDs(provider)
	if !ok {
		return ErrBridgeUnavailable
	}
	b, err := d.store.GetEBridge(ctx, bridgeID)
	if err != nil {
		return err
	}
	if b == nil {
		return ErrBridgeUnavailable
	}
	return d.client.Disconnect(ctx, *b, serviceID, connectionID, ticket)
}

func (d *Directory) SearchBanks(ctx context.Context, t imports.EBridgeTarget, query string) []model.EBridgeBank {
	return d.client.SearchBanks(ctx, t.Bridge, t.Service.ID, query)
}
