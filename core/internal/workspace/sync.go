package workspace

import (
	"context"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"sync"
	"time"
)

// Only opaque invalidations are shared. Always reload under the current SSH
// identity, including after a missed sequence, reconnect or queue overflow.
type revision struct {
	epoch string
	seq   int
	next  chan struct{}
	refs  int
}

var registry = struct {
	sync.Mutex
	entries map[string]*revision
}{entries: map[string]*revision{}}

func register(ctx context.Context, key string) {
	registry.Lock()
	defer registry.Unlock()
	if registry.entries[key] == nil {
		registry.entries[key] = &revision{epoch: identity.ID(), next: make(chan struct{})}
	}
	r := registry.entries[key]
	r.refs++
	context.AfterFunc(ctx, func() {
		registry.Lock()
		defer registry.Unlock()
		r.refs--
		if r.refs == 0 {
			delete(registry.entries, key)
		}
	})
}
func invalidate(key string) {
	registry.Lock()
	defer registry.Unlock()
	if r := registry.entries[key]; r != nil {
		r.seq++
		close(r.next)
		r.next = make(chan struct{})
	}
}
func (s *Space) syncWait(ctx context.Context, r Request) (any, error) {
	registry.Lock()
	v := registry.entries[s.editorSubject]
	if v == nil {
		registry.Unlock()
		return nil, Conflict
	}
	wake := v.next
	wait := v.epoch == r.Token && v.seq == r.Offset
	registry.Unlock()
	if wait {
		select {
		case <-wake:
		case <-time.After(20 * time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	s.agent.Lock()
	running := s.agent.stop != nil
	s.agent.Unlock()
	registry.Lock()
	defer registry.Unlock()
	return Object{"running": running, "epoch": v.epoch, "sequence": v.seq, "changed": v.seq != r.Offset || v.epoch != r.Token, "gap": v.epoch != r.Token || v.seq > r.Offset+1}, nil
}
