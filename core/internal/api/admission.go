package api

import (
	"sync"
	"time"
)

const helloTimeout = 5 * time.Second

// An upgrade may not claim control capacity. Only an authenticated, scoped
// operation can promote a pending lease. No network I/O under this mutex.
type socketLane int

const (
	pendingLane socketLane = iota
	streamLane
	controlLane
)

var laneLimits = [...]struct{ global, owner int }{
	pendingLane: {16, 8},
	streamLane:  {32, 32},
	controlLane: {12, 8},
}

type socketAdmission struct {
	sync.Mutex
	used [3]int
}
type socketLease struct {
	pool     *socketAdmission
	auth     *session
	lane     socketLane
	released bool
}

func (q *socketAdmission) take(a *session, l socketLane) bool {
	if a.ctx.Err() != nil || q.used[l] >= laneLimits[l].global || a.socketUse[l] >= laneLimits[l].owner {
		return false
	}
	q.used[l]++
	a.socketUse[l]++
	return true
}
func (q *socketAdmission) begin(a *session) *socketLease {
	q.Lock()
	defer q.Unlock()
	if !q.take(a, pendingLane) {
		return nil
	}
	return &socketLease{pool: q, auth: a, lane: pendingLane}
}
func (l *socketLease) promote(lane socketLane) bool {
	q := l.pool
	q.Lock()
	defer q.Unlock()
	if l.released || l.lane != pendingLane || lane == pendingLane || !q.take(l.auth, lane) {
		return false
	}
	q.used[pendingLane]--
	l.auth.socketUse[pendingLane]--
	l.lane = lane
	return true
}
func (l *socketLease) release() {
	q := l.pool
	q.Lock()
	defer q.Unlock()
	if !l.released {
		q.used[l.lane]--
		l.auth.socketUse[l.lane]--
		l.released = true
	}
}
