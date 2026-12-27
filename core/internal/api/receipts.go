package api

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"strings"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

type receiptConnection struct {
	SID        string `json:"sid"`
	Generation int    `json:"generation"`
}

func (s *Server) receiptScope(a *session, sid string, generation int) (store.ReceiptScope, int, error) {
	for _, v := range s.remote.List(a.owner) {
		if v.ID != sid || v.Profile == "" || v.State != "ready" || v.Stale || !v.IdentityVerified || generation != 0 && generation != v.Generation {
			continue
		}
		if space := s.remote.Space(a.owner, sid, v.Generation); space != nil && space.VerifiedIdentity() {
			return store.ReceiptScope{Owner: a.owner, Profile: v.Profile, Subject: space.DraftScope()}, v.Generation, nil
		}
	}
	return store.ReceiptScope{}, 0, sql.ErrNoRows
}

func receiptAccount(a githubAccount) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(a.Login+"\x00"+a.Revision)))
}

func (s *Server) accountScope(a *session, scope store.ReceiptScope) store.ReceiptScope {
	if account, err := s.githubCredential(a.ctx); err == nil && account.Verified {
		scope.Account = receiptAccount(account)
	}
	return scope
}

func (s *Server) receiptList(a *session, sid string) (any, error) {
	scope, _, err := s.receiptScope(a, sid, 0)
	if err != nil {
		return nil, err
	}
	scope = s.accountScope(a, scope)
	items, err := s.db.Receipts(scope)
	if err == nil {
		current, _, e := s.receiptScope(a, sid, 0)
		if e != nil || current.Subject != scope.Subject || s.accountScope(a, current).Account != scope.Account {
			return nil, store.ErrConflict
		}
	}
	local := scope
	local.Account = ""
	_, localWarning := a.receiptWarnings.Load(local)
	_, accountWarning := a.receiptWarnings.Load(scope)
	return obj{"items": items, "warning": localWarning || accountWarning}, err
}

func (s *Server) receiptDismiss(a *session, path string, raw []byte) (any, error) {
	parts := strings.Split(path, "/")
	var in struct {
		Generation int    `json:"generation"`
		Receipt    string `json:"receipt"`
	}
	if len(parts) != 4 || parts[3] != "dismiss" || !uuid.MatchString(parts[2]) || !decode(raw, &in) || !uuid.MatchString(in.Receipt) || in.Generation < 1 {
		return nil, store.ErrInput
	}
	scope, _, err := s.receiptScope(a, parts[2], in.Generation)
	if err != nil {
		return nil, err
	}
	return obj{}, s.db.AcknowledgeReceipt(s.accountScope(a, scope), in.Receipt)
}

func receiptOperation(req workspace.Request) (string, string) {
	if req.Action == "git-action" && req.Git != nil && store.ValidReceiptAction("git", req.Git.Operation) {
		return "git", req.Git.Operation
	}
	if req.Action == "docker" && req.Docker != nil && req.Docker.Confirm && store.ValidReceiptAction("docker", req.Docker.Op) {
		return "docker", req.Docker.Op
	}
	return "", ""
}
func streamReceiptStatus(module string, entered bool, result any, err error) string {
	if !entered {
		return "failed"
	}
	if module == "git" {
		// Git mutations return explicit action results after attempting SSH
		// dispatch. Plain errors are pre-dispatch validation/transport failures.
		if v, ok := result.(workspace.GitActionResult); ok {
			if v.Code == "GIT_UNKNOWN" {
				return "unknown"
			}
			if v.Code == "OK" && v.Exit == 0 {
				return "succeeded"
			}
		}
		return "failed"
	}
	if err == nil {
		return "succeeded"
	}
	switch workspace.Code(err) {
	case "CANCELED", "IO_ERROR", "DOCKER_UNKNOWN", "DISCONNECTED", "TIMEOUT":
		return "unknown"
	default:
		return "failed"
	}
}

func (s *Server) finishReceipt(a *session, scope store.ReceiptScope, id, status string) {
	// Retry only bookkeeping, never the mutation. Identical terminal status
	// is idempotent; a different terminal result cannot be overwritten.
	for range 2 {
		if s.db.FinishReceipt(a.owner, id, status) == nil {
			return
		}
	}
	a.receiptWarnings.Store(scope, true)
}

func (s *Server) beginGitHubReceipt(a *session, account githubAccount, connection receiptConnection, action string) (func(error), error) {
	if !uuid.MatchString(connection.SID) || connection.Generation < 1 {
		return nil, store.ErrInput
	}
	scope, gen, err := s.receiptScope(a, connection.SID, connection.Generation)
	if err != nil {
		return nil, err
	}
	scope.Account = receiptAccount(account)
	id := identity.ID()
	if err = s.db.BeginReceipt(scope, id, connection.SID, gen, "github", action); err != nil {
		return nil, err
	}
	return func(err error) {
		status := "succeeded"
		if err == githubUncertain {
			status = "unknown"
		} else if err != nil {
			status = "failed"
		}
		s.finishReceipt(a, scope, id, status)
	}, nil
}
