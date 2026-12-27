package api

import (
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

type operationLease struct{ until time.Time }

// Server.auth protects both idle and the operation set. A running transfer
// can outlive idle, but passive reconnects cannot chain leases past idle.
func (a *session) expired(now time.Time) bool {
	if !now.Before(a.expiry) || a.ctx.Err() != nil {
		return true
	}
	if now.Before(a.idle) {
		return false
	}
	for lease := range a.operations {
		if now.Before(lease.until) {
			return false
		}
	}
	return true
}

// Binary PTY input also carries emulator replies to remote queries. Only
// the visible browser's activity endpoint reports interactive input.
func (s *Server) terminalAllowed(a *session, now time.Time) bool {
	s.auth.Lock()
	defer s.auth.Unlock()
	return !a.expired(now)
}

func (s *Server) activity(a *session, now time.Time) bool {
	s.auth.Lock()
	defer s.auth.Unlock()
	if a.expired(now) {
		return false
	}
	a.idle = now.Add(30 * time.Minute)
	return true
}

func (s *Server) hold(a *session, now time.Time, limit time.Duration) func() {
	s.auth.Lock()
	defer s.auth.Unlock()
	if a.expired(now) || !now.Before(a.idle) {
		return func() {}
	}
	lease := &operationLease{now.Add(min(limit, 2*time.Hour))}
	if a.operations == nil {
		a.operations = make(map[*operationLease]bool)
	}
	a.operations[lease] = true
	return func() {
		s.auth.Lock()
		delete(a.operations, lease)
		s.auth.Unlock()
	}
}

func explicitWrite(r workspace.Request) bool {
	switch r.Action {
	case "git-action", "create", "mkdir", "move", "copy", "trash", "delete", "restore", "undo", "redo", "chmod", "archive", "extract":
		return true
	case "transfer":
		return r.Transfer != nil && (r.Transfer.Op == "enqueue" || r.Transfer.Op == "retry")
	case "docker":
		return r.Docker != nil && r.Docker.Confirm && r.Docker.Op != "logs"
	case "browser":
		return r.Mode == "start"
	}
	return false
}
