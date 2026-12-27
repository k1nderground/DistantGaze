package vault

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/zalando/go-keyring"
	"golang.org/x/crypto/argon2"
	"sync"
)

var Locked = errors.New("vault locked")

type Local struct {
	mu       sync.Mutex
	db       *sql.DB
	portable bool
	key      []byte
}

func New(db *sql.DB, mode string) *Local { return &Local{db: db, portable: mode == "portable"} }
func (v *Local) Lock() error             { v.mu.Lock(); defer v.mu.Unlock(); clear(v.key); v.key = nil; return nil }
func (v *Local) Ready() bool             { v.mu.Lock(); defer v.mu.Unlock(); return len(v.key) > 0 }
func random(n int) []byte                { b := make([]byte, n); rand.Read(b); return b }
func crypt(key []byte, id string, data []byte, seal bool) ([]byte, error) {
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, Locked
	}
	a, e := cipher.NewGCMWithRandomNonce(block)
	if e != nil {
		return nil, e
	}
	if seal {
		return a.Seal(nil, nil, data, []byte(id)), nil
	}
	return a.Open(nil, nil, data, []byte(id))
}
func (v *Local) Unlock(ctx context.Context, password []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	var blob []byte
	err := v.db.QueryRowContext(ctx, "SELECT ciphertext FROM vault WHERE id='master-v1'").Scan(&blob)
	create := err == sql.ErrNoRows
	if err != nil && !create {
		return err
	}
	if create {
		blob = random(16)
	}
	if !create && len(blob) != 16+12+32+16 {
		return Locked
	}
	var wrap []byte
	var pendingAccount string
	defer func() {
		if pendingAccount != "" {
			// A failed commit can have an ambiguous result. Never destroy the
			// protector if the associated record might have reached disk.
			var n int
			if v.db.QueryRow("SELECT count(*) FROM vault WHERE id='master-v1' AND substr(ciphertext,1,16)=?", blob[:16]).Scan(&n) == nil && n == 0 {
				_ = keyring.Delete("DistantGaze", pendingAccount)
			}
		}
	}()
	if v.portable {
		if len(password) < 10 || len(password) > 1024 {
			return Locked
		}
		wrap = argon2.IDKey(password, blob[:16], 3, 64*1024, 4, 32)
	} else {
		account := base64.RawURLEncoding.EncodeToString(blob[:16])
		if create {
			if keyring.Set("DistantGaze", account, identity.Token()) != nil {
				return Locked
			}
			pendingAccount = account
		}
		encoded, e := keyring.Get("DistantGaze", account)
		if e != nil {
			return Locked
		}
		wrap, e = base64.RawURLEncoding.DecodeString(encoded)
		if e != nil || len(wrap) != 32 {
			return Locked
		}
	}
	defer clear(wrap)
	if create {
		data := random(32)
		defer clear(data)
		sealed, e := crypt(wrap, "master-v1", data, true)
		if e != nil {
			return e
		}
		blob = append(blob, sealed...)
		if _, e = v.db.ExecContext(ctx, "INSERT INTO vault VALUES('master-v1',?)", blob); e != nil {
			return e
		}
	}
	pendingAccount = ""
	key, e := crypt(wrap, "master-v1", blob[16:], false)
	if e != nil {
		return Locked
	}
	clear(v.key)
	v.key = key
	return nil
}
func (v *Local) Put(ctx context.Context, id string, data []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	sealed, e := crypt(v.key, id, data, true)
	if e != nil {
		return e
	}
	_, e = v.db.ExecContext(ctx, "INSERT INTO vault VALUES(?,?)", "secret:"+id, sealed)
	return e
}
func (v *Local) Get(ctx context.Context, id string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	var raw []byte
	if e := v.db.QueryRowContext(ctx, "SELECT ciphertext FROM vault WHERE id=?", "secret:"+id).Scan(&raw); e != nil {
		return nil, e
	}
	return crypt(v.key, id, raw, false)
}
func (v *Local) Delete(ctx context.Context, id string) error {
	_, e := v.db.ExecContext(ctx, "DELETE FROM vault WHERE id=?", "secret:"+id)
	return e
}

// ReplaceGitHub stores one local account. This is independent of every SSH
// credential or workspace; ciphertext is authenticated to this fixed identity.
func (v *Local) ReplaceGitHub(ctx context.Context, data []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	const id = "github-account-v1"
	sealed, e := crypt(v.key, id, data, true)
	if e != nil {
		return e
	}
	_, e = v.db.ExecContext(ctx, "INSERT INTO vault VALUES(?,?) ON CONFLICT(id) DO UPDATE SET ciphertext=excluded.ciphertext", "secret:"+id, sealed)
	return e
}
