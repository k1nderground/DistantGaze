package vault

import (
	"context"
	"errors"
	"strings"
)

var ErrDraftQuota = errors.New("draft quota exceeded")

// Drafts use the same authenticated encryption as credentials but a separate
// identifier namespace and bounded quota. Never write plaintext to the DB.
func (v *Local) DraftPut(ctx context.Context, scope, id string, data []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	key := "draft:" + scope + ":" + id
	sealed, e := crypt(v.key, key, data, true)
	if e != nil {
		return e
	}
	var count int
	if e = v.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM vault WHERE id LIKE ? AND id<>?", "secret:draft:"+scope+":%", "secret:"+key).Scan(&count); e != nil {
		return e
	}
	if count >= 16 {
		return ErrDraftQuota
	}
	_, e = v.db.ExecContext(ctx, "INSERT INTO vault VALUES(?,?) ON CONFLICT(id) DO UPDATE SET ciphertext=excluded.ciphertext", "secret:"+key, sealed)
	return e
}
func (v *Local) DraftList(ctx context.Context, scope string) ([]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.key) == 0 {
		return nil, Locked
	}
	prefix := "secret:draft:" + scope + ":"
	rows, e := v.db.QueryContext(ctx, "SELECT id FROM vault WHERE id LIKE ? LIMIT 16", prefix+"%")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			return nil, e
		}
		ids = append(ids, strings.TrimPrefix(id, prefix))
	}
	return ids, rows.Err()
}
