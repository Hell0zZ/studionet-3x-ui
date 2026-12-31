package service

import (
	"errors"
	"sync"
	"time"
)

// Never add a feed, link, credentials or diagnostics to this wire type.
type StudioEvent struct {
	Type     string `json:"type"`
	ServerID string `json:"server_id"`
	Revision string `json:"revision,omitempty"`
}

type StudioWatch struct {
	Ready  StudioEvent
	Events <-chan StudioEvent
	close  func()
}

func (w *StudioWatch) Close() { w.close() }

var ErrStudioWatchLimit = errors.New("too many subscription watches")

const (
	maxStudioWatches = 256
	maxGrantWatches  = 16
	studioEventDelay = 120 * time.Millisecond
)

// The registry never stores a snapshot or an upstream secret. One refresh
// per active grant/feature profile, not per connection. Lock order:
// relayMutex -> studioLock -> registry. No DB calls or socket writes under the registry lock.
var studioEvents = struct {
	sync.Mutex
	groups     map[studioFeedKey]*studioWatchGroup
	count      int
	generation uint64
}{groups: make(map[studioFeedKey]*studioWatchGroup)}

type studioWatchGroup struct {
	key                     studioFeedKey
	grant, server, revision string
	owner                   int
	legacy                  bool
	clients                 map[chan StudioEvent]struct{}
	timer                   *time.Timer
	due                     time.Time
}

func init() {
	// Covers ordinary inbound/client edits as well as relay create/edit/delete.
	RegisterSubDataInvalidator(InvalidateStudioEvents)
}

func WatchStudio(token, protocols, features string) (*StudioWatch, error) {
	k, err := studioFeedIdentity(token, protocols, features)
	if err != nil {
		return nil, err
	}
	// Serialize the first read and registration with grant mutations. Events
	// arriving before the HTTP upgrade finishes wait in the one-element queue.
	relayMutex.Lock()
	defer relayMutex.Unlock()
	studioLock.Lock()
	defer studioLock.Unlock()
	studioEvents.Lock()
	before := studioEvents.generation
	studioEvents.Unlock()
	snap, err := k.snapshotLocked(new(XrayService).IsXrayRunning())
	if err != nil {
		return nil, err
	}
	studioEvents.Lock()
	defer studioEvents.Unlock()
	used := 0
	for _, group := range studioEvents.groups {
		if group.grant == snap.grant {
			used += len(group.clients)
		}
	}
	if studioEvents.count >= maxStudioWatches || used >= maxGrantWatches {
		return nil, ErrStudioWatchLimit
	}
	g := studioEvents.groups[k]
	if g == nil {
		g = &studioWatchGroup{key: k, grant: snap.grant, server: snap.server, owner: snap.owner, clients: make(map[chan StudioEvent]struct{})}
		studioEvents.groups[k] = g
	}
	g.update(snap)
	// Non-relay hooks (e.g. Xray exit) need not hold studioLock. Reconcile
	// if one fired after the first read but before the watch was registered.
	if before != studioEvents.generation {
		g.schedule(time.Now().Add(studioEventDelay))
	}
	ch := make(chan StudioEvent, 1)
	g.clients[ch] = struct{}{}
	studioEvents.count++
	return &StudioWatch{
		Ready:  StudioEvent{Type: "ready", ServerID: snap.server, Revision: snap.revision},
		Events: ch,
		close: func() {
			studioEvents.Lock()
			defer studioEvents.Unlock()
			if _, ok := g.clients[ch]; !ok {
				return
			}
			close(ch)
			delete(g.clients, ch)
			studioEvents.count--
			if len(g.clients) == 0 {
				g.detach(false)
			}
		},
	}, nil
}

// Delay bursts, but never move an already scheduled update further out.
func (g *studioWatchGroup) schedule(at time.Time) {
	if g.timer != nil && (!at.Before(g.due) || !g.timer.Stop()) {
		return
	}
	g.due = at
	g.timer = time.AfterFunc(time.Until(at), g.refresh)
}

// InvalidateStudioEvents can be called by hooks holding unrelated locks.
func InvalidateStudioEvents() { dirtyStudioFeeds(0, "") }

func dirtyStudioFeeds(owner int, grant string) {
	studioEvents.Lock()
	defer studioEvents.Unlock()
	studioEvents.generation++
	at := time.Now().Add(studioEventDelay)
	for _, g := range studioEvents.groups {
		if (owner == 0 || owner == g.owner || g.legacy) && (grant == "" || grant == g.grant) {
			g.schedule(at)
		}
	}
}

func (g *studioWatchGroup) refresh() {
	// Wait for any proxy switch (including rollback) to finish before taking
	// the snapshot. Never interrupt forwarding or initiate a network probe.
	relayMutex.Lock()
	defer relayMutex.Unlock()
	studioLock.Lock()
	defer studioLock.Unlock()
	studioEvents.Lock()
	if studioEvents.groups[g.key] != g {
		studioEvents.Unlock()
		return
	}
	g.timer = nil
	studioEvents.Unlock()

	end, ok := BeginDatabaseWork()
	if !ok {
		studioEvents.Lock()
		g.detach(false)
		studioEvents.Unlock()
		return
	}
	defer end()
	snap, err := g.key.snapshotLocked(new(XrayService).IsXrayRunning())
	studioEvents.Lock()
	defer studioEvents.Unlock()
	if studioEvents.groups[g.key] != g {
		// The last socket closed while the snapshot was being read.
		return
	}
	if err != nil {
		// A storage failure is not a revocation. Close so the client can
		// reconnect, authenticate again and reconcile from a fresh ready.
		g.detach(errors.Is(err, ErrStudioAuth))
		return
	}
	g.update(snap)
}

func (g *studioWatchGroup) update(s studioFeedSnapshot) {
	g.legacy = s.legacy
	if s.revision != g.revision {
		g.revision = s.revision
		g.send(StudioEvent{Type: "changed", ServerID: g.server, Revision: g.revision})
	}
	// A quality verdict can expire without a DB write. One local deadline
	// suffices; no recurring timer, traffic probe or DNS lookup.
	var first int64
	for _, n := range s.nodes {
		if d := n.Dynamic; d != nil && d.QualityExpiresAt > 0 && d.QualityResult != "expired" && (first == 0 || d.QualityExpiresAt < first) {
			first = d.QualityExpiresAt
		}
	}
	if first != 0 {
		g.schedule(time.UnixMilli(first + 1))
	}
}

func (g *studioWatchGroup) send(e StudioEvent) {
	for ch := range g.clients {
		// Only the latest revision is useful; revoked supersedes any change.
		select {
		case <-ch:
		default:
		}
		ch <- e
	}
}

func (g *studioWatchGroup) detach(revoked bool) {
	if studioEvents.groups[g.key] != g {
		return
	}
	delete(studioEvents.groups, g.key)
	if g.timer != nil {
		g.timer.Stop()
	}
	if revoked {
		g.send(StudioEvent{Type: "revoked", ServerID: g.server})
	}
	for ch := range g.clients {
		close(ch)
	}
	studioEvents.count -= len(g.clients)
	clear(g.clients)
}

func revokeStudioGrant(id string) {
	studioEvents.Lock()
	defer studioEvents.Unlock()
	for _, g := range studioEvents.groups {
		if g.grant == id {
			g.detach(true)
		}
	}
}

// A restored database may have entirely different grants.
func closeStudioWatches() {
	studioEvents.Lock()
	defer studioEvents.Unlock()
	for _, g := range studioEvents.groups {
		g.detach(false)
	}
}
