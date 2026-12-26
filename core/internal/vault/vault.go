// Package vault defines the credential boundary. No plaintext fallback.
package vault

import "context"

type Vault interface {
	Unlock(context.Context, []byte) error
	Lock() error
	Put(context.Context, string, []byte) error
	Get(context.Context, string) ([]byte, error)
	Delete(context.Context, string) error
}
