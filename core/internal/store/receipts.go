package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// Receipt-only jobs are deliberately excluded from jobs.Manager (profile_id IS
// NOT NULL). In-flight rows become unknown on Core restart; no work is replayed.
type Receipt struct {
	ID         string `json:"id"`
	Module     string `json:"module"`
	Action     string `json:"action"`
	Result     string `json:"result"`
	Generation int    `json:"generation"`
	CreatedAt  string `json:"createdAt"`
}

var ErrReceiptLimit = errors.New("receipt scope limit")

type ReceiptScope struct {
	Owner, Profile, Subject, Account string
}

func ValidReceiptAction(module, action string) bool {
	var allowed string
	switch module {
	case "git":
		allowed = "init clone stage unstage applyHunk commit amend checkout createBranch renameBranch deleteBranch stashCreate stashApply stashPop stashDrop tagCreate tagDelete tagPush remoteAdd remoteEdit remoteRemove fetch pull push merge rebase cherryPick revert reset restorePath resolveConflict continue abort"
	case "docker":
		allowed = "recover create recreate start stop restart remove update build pull tag image-remove volume-create volume-remove network-create network-remove connect disconnect compose-build compose-pull compose-start compose-stop compose-restart compose-up compose-down compose-orphans compose-volumes"
	case "github":
		allowed = "publish pull-create"
	default:
		return false
	}
	return slices.Contains(strings.Fields(allowed), action)
}

const receiptFamily = `owner=? AND profile_id=? AND json_extract(metadata_json,'$.scope')=?
 AND ((?='' AND kind IN ('receipt.git','receipt.docker')) OR (?!='' AND kind='receipt.github' AND json_extract(metadata_json,'$.account')=?))`

func (s *Store) BeginReceipt(scope ReceiptScope, id, sid string, generation int, module, action string) error {
	if scope.Owner == "" || scope.Profile == "" || scope.Subject == "" || id == "" || sid == "" || generation < 1 {
		return ErrInput
	}
	if !ValidReceiptAction(module, action) || (module == "github") != (scope.Account != "") {
		return ErrInput
	}
	metadata, err := json.Marshal(map[string]string{"scope": scope.Subject, "account": scope.Account, "action": action})
	if err != nil {
		return err
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Explicitly acknowledged receipts may be pruned. Never discard unknown
	// outcomes merely to make room for additional writes.
	args := []any{scope.Owner, scope.Profile, scope.Subject, scope.Account, scope.Account, scope.Account}
	if _, err = tx.Exec("DELETE FROM jobs WHERE "+receiptFamily+" AND status='acknowledged'", args...); err != nil {
		return err
	}
	var outstanding int
	if err = tx.QueryRow("SELECT count(*) FROM jobs WHERE "+receiptFamily, args...).Scan(&outstanding); err != nil {
		return err
	}
	if outstanding >= 500 {
		return ErrReceiptLimit
	}
	if _, err = tx.Exec(`INSERT INTO jobs(id,owner,profile_id,session_generation,kind,status,result_ref,metadata_json,created_at,updated_at)
		VALUES(?,?,?,?,?,'running',?,?,?,?)`, id, scope.Owner, scope.Profile, generation, "receipt."+module, sid, string(metadata), now(), now()); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) FinishReceipt(owner, id, status string) error {
	switch status {
	case "succeeded", "failed", "unknown":
	default:
		return ErrInput
	}
	return changed(s.Exec(`UPDATE jobs SET status=?,updated_at=? WHERE id=? AND owner=? AND profile_id IS NOT NULL
		AND kind IN ('receipt.git','receipt.docker','receipt.github') AND status IN ('running',?)`, status, now(), id, owner, status))
}

const receiptFilter = `owner=? AND profile_id=? AND kind IN ('receipt.git','receipt.docker','receipt.github')
	AND json_extract(metadata_json,'$.scope')=? AND (kind!='receipt.github' OR (?!='' AND json_extract(metadata_json,'$.account')=?))`

func (s *Store) Receipts(scope ReceiptScope) ([]Receipt, error) {
	out := []Receipt{}
	rows, err := s.Query(`SELECT id,substr(kind,9),json_extract(metadata_json,'$.action'),status,session_generation,created_at
		FROM jobs WHERE `+receiptFilter+` AND status!='acknowledged' ORDER BY rowid DESC`, scope.Owner, scope.Profile, scope.Subject, scope.Account, scope.Account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Receipt
		if err = rows.Scan(&r.ID, &r.Module, &r.Action, &r.Result, &r.Generation, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) AcknowledgeReceipt(scope ReceiptScope, id string) error {
	err := changed(s.Exec(`UPDATE jobs SET status='acknowledged',updated_at=? WHERE `+receiptFilter+` AND id=? AND status IN ('succeeded','failed','unknown')`,
		now(), scope.Owner, scope.Profile, scope.Subject, scope.Account, scope.Account, id))
	if err == ErrConflict {
		return sql.ErrNoRows
	}
	return err
}
