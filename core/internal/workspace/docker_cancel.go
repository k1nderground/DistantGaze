package workspace

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"golang.org/x/crypto/ssh"
)

var dockerBusy = errors.New("DOCKER_BUSY")

// No output, paths, credentials or SSH handles are shared across users.
// An ambiguous operation fences the actual Engine, not just its context alias.
type uncertainWrite struct {
	id, owner    string
	recoverAfter time.Time
}

var uncertain sync.Map

func pendingWrite(id string) *uncertainWrite {
	v, _ := uncertain.Load(id)
	p, _ := v.(*uncertainWrite)
	return p
}
func (p *uncertainWrite) ticket(scope, version string) string {
	return hash(p.id + "\x00" + scope + "\x00" + version)
}
func (d *engine) describeFence(result Object) {
	result["uncertain"] = false
	result["recovery"] = ""
	if p := pendingWrite(d.daemonID); p != nil {
		result["uncertain"] = true
		if p.owner == d.identity && time.Now().After(p.recoverAfter) {
			result["recovery"] = p.ticket(d.identity, result["version"].(string))
		}
	}
}

func (d *engine) quarantine(q *DockerRequest) {
	p := &uncertainWrite{id: identity.Token(), owner: d.identity, recoverAfter: time.Now().Add(12 * time.Second)}
	if d.intent != "" {
		p.id = d.intent
	}
	uncertain.Store(d.daemonID, p)
	// A changed tag or a quiet event stream cannot prove which client wrote it.
	// Only a successful exit for this exact invocation can clear it automatically.
	scope := DockerRequest{Context: q.Context, Daemon: d.identity, Op: "reconcile"}
	go d.reconcile(scope, p)
}
func (d *engine) reconcile(scope DockerRequest, p *uncertainWrite) {
	ctx, cancel := context.WithTimeout(d.s.ctx, 12*time.Second)
	defer cancel()
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	late := d.late
	for pendingWrite(d.daemonID) == p {
		select {
		case <-ctx.Done():
			return
		case e := <-late:
			late = nil
			if e == nil {
				d.resolvePending(p)
				return
			}
		case <-tick.C:
			if !d.s.Acquire() {
				continue
			}
			probe, stop := context.WithTimeout(ctx, 3*time.Second)
			current, err := d.s.dockerEngine(probe, &scope)
			if err == nil {
				_, err = current.inventory()
			}
			stop()
			d.s.Release()
			d.s.log("Docker", "reconcile", err, nil)
		}
	}
}

// The channel, including stdin/stdout writers, belongs to the worker. Never
// inspect its output buffers before Wait has joined the SSH copying routines.
type cliSession interface {
	Start(string) error
	Wait() error
	Signal(ssh.Signal) error
	Close() error
}

func awaitCLI(ctx context.Context, ch cliSession, command string) (error, <-chan error) {
	return waitOwnedCLI(ctx, ch, command, func() {})
}
func waitOwnedCLI(ctx context.Context, ch cliSession, command string, release func()) (error, <-chan error) {
	if err := ctx.Err(); err != nil {
		ch.Close()
		release()
		return err, nil
	}
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer release()
		err := ctx.Err()
		if err == nil {
			err = ch.Start(command)
		}
		if err == nil {
			err = ch.Wait()
		}
		close(finished)
		done <- err
		ch.Close()
	}()
	select {
	case err := <-done:
		return err, nil
	case <-ctx.Done():
		select {
		case err := <-done:
			return err, nil
		default:
		}
		// Signal only the process group for this SSH exec request. Never kill
		// a daemon or tear down the shared client. Signal delivery is not proof.
		go func() { _ = ch.Signal(ssh.SIGTERM) }()
		time.AfterFunc(750*time.Millisecond, func() {
			select {
			case <-finished:
				return
			default:
				_ = ch.Close()
			}
		})
		return ctx.Err(), done
	}
}
