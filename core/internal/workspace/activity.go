package workspace

import (
	"database/sql"
	"github.com/k1nderground/DistantGaze/core/internal/journal"
	"strings"
	"time"
)

// Authentication failures describe the local profile, not a verified server UID.
func Attempts(db *sql.DB, profile, endpoint, user string) journal.Log {
	return journal.Log{DB: db, Scope: hash(strings.Join([]string{"attempts", profile, endpoint, user}, "\x00")), User: user}
}
func (s *Space) journal() journal.Log { return journal.Log{DB: s.db, Scope: s.scope, User: s.user} }
func (s *Space) Connection(action string, passive bool) {
	if s.limitedIdentity {
		return
	}
	span, e := s.journal().Begin(time.Now(), "SSH", action, passive)
	if e == nil {
		span.End(time.Now(), "OK")
	}
}
func member(list, v string) bool {
	return v != "" && !strings.ContainsAny(v, " \t\r\n") && strings.Contains(" "+list+" ", " "+v+" ")
}

// Only fixed operation codes cross the persistence boundary. No request,
// path, terminal input, raw command or error detail is serialized.
func (s *Space) beginEvent(r Request) func(error) {
	if s.limitedIdentity {
		return nil
	}
	module, action := "SFTP", r.Action
	write := true
	switch {
	case member("create mkdir copy move upload delete chmod restore trash undo redo extract archive", action):
	case member("download search size", action) || action == "list" && r.Mode != "poll" && r.Token == "":
		write = false
	case action == "editor-open" && r.Mode != "poll":
		module = "Editor"
		write = false
	case member("git-diff git-history git-conflict", action):
		module = "Git"
		write = false
	case action == "editor-save":
		module = "Editor"
	case action == "git-action" && r.Git != nil:
		module = "Git"
		action = r.Git.Operation
		if !member("init clone stage unstage applyHunk commit amend checkout createBranch renameBranch deleteBranch stashCreate stashApply stashPop stashDrop tagCreate tagDelete tagPush remoteAdd remoteEdit remoteRemove fetch pull push merge rebase cherryPick revert reset restorePath resolveConflict continue abort", action) {
			action = "git-action"
		}
	case action == "docker" && r.Docker != nil:
		module = "Docker"
		action = r.Docker.Op
		if member("inventory events contexts stats", action) {
			return nil
		}
		if !member("create recreate start stop restart remove update build pull tag image-remove volume-create volume-remove network-create network-remove connect disconnect recover services inspect logs", action) && composeActions[action] == nil {
			return nil
		}
		write = !member("services inspect logs", action)
	case action == "agent-start" && r.Mode == "resubscribe":
		return nil
	case member("agent-install agent-remove agent-stop agent-start agent-rollback audit-enable audit-remove", action):
		module = "Agent"
	default:
		return nil
	}
	span, e := s.journal().Begin(time.Now(), module, action, false)
	return func(err error) {
		if write {
			invalidate(s.editorSubject)
		}
		if e != nil {
			return
		}
		result := "OK"
		if err != nil {
			result = Code(err)
		}
		span.End(time.Now(), result)
	}
}
