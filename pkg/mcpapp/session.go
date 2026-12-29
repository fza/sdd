package mcpapp

import (
	"context"
	"sync"

	"github.com/networkteam/sdd/internal/presenters"
	sdd "github.com/networkteam/sdd/pkg/application"
)

// shellSession is the server's in-memory replay of one durable session, keyed
// by session ID and shared by every connection that presents its handle. It
// holds no authorization: the handle is the capability, the store is the
// authority, and this is a cache (d-cpt-aen). mu serializes the tool calls
// that drive it.
type shellSession struct {
	mu   sync.Mutex
	root *sdd.WorkflowSession
	// pages holds, per tool, the pages of its last result too large for one,
	// which later calls naming a page serve without running the read again.
	pages map[string][]string
	// pageReads holds, per tool, the full reads of its paged result waiting
	// on the pages not yet served.
	pageReads map[string]pageRead
	// call is the callKey of the call in flight; pagedCall is the callKey of
	// the call before it when that call's answer was paged. repeatsPaged is
	// set while the call in flight repeats it.
	call         string
	pagedCall    string
	repeatsPaged bool
}

type pageRead struct {
	full     []string
	unserved map[int]bool
	// instance is the capture a gather's pages belong to.
	instance string
}

// flushServed records the pieces this call served into the session ledger.
func (ss *shellSession) flushServed(ctx context.Context, identity sdd.RequestIdentity) error {
	return ss.root.RecordPieces(ctx, identity)
}

// repeats applies the no-repeat rule of the call in flight to a read the tool
// renders.
func (ss *shellSession) repeats() *presenters.Repeats {
	return &presenters.Repeats{Held: ss.root.HoldsEntry, Served: ss.root.ServeEntry}
}

// sessionCache holds the loaded sessions by ID.
type sessionCache struct {
	mu   sync.Mutex
	byID map[sdd.SessionID]*shellSession
}

func newSessionCache() *sessionCache {
	return &sessionCache{byID: map[sdd.SessionID]*shellSession{}}
}

func (c *sessionCache) get(id sdd.SessionID) *shellSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byID[id]
}

// put caches a freshly loaded session, returning whichever load won when two
// raced for the same ID.
func (c *sessionCache) put(ss *shellSession) *shellSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing := c.byID[ss.root.ID()]; existing != nil {
		return existing
	}
	c.byID[ss.root.ID()] = ss
	return ss
}

func (c *sessionCache) evict(id sdd.SessionID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byID, id)
}
