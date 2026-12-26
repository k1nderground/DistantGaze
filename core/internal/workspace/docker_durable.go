package workspace

import (
	"database/sql"
	"sync"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

// Journal before dispatch. A crash between daemon acceptance and the reply
// must leave writes fenced even if no result reached the browser.
var fenceMu sync.Mutex

func (d *engine) restorePending() error {
	fenceMu.Lock()
	defer fenceMu.Unlock()
	if pendingWrite(d.daemonID) != nil {
		return nil
	}
	var p uncertainWrite
	var deadline int64
	e := d.s.db.QueryRow("SELECT id,owner,unlock FROM docker_pending WHERE daemon=?", hash(d.daemonID)).Scan(&p.id, &p.owner, &deadline)
	if e == sql.ErrNoRows {
		return nil
	}
	if e != nil {
		return e
	}
	p.recoverAfter = time.UnixMilli(deadline)
	uncertain.Store(d.daemonID, &p)
	return nil
}
func (d *engine) beginPending() error {
	fenceMu.Lock()
	defer fenceMu.Unlock()
	d.intent = identity.Token()
	_, e := d.s.db.Exec("INSERT INTO docker_pending VALUES(?,?,?,?)", hash(d.daemonID), d.intent, d.identity, time.Now().Add(12*time.Second).UnixMilli())
	if e != nil {
		return dockerBusy
	}
	return nil
}
func (d *engine) resolvePending(p *uncertainWrite) bool {
	fenceMu.Lock()
	defer fenceMu.Unlock()
	if d.s.db != nil {
		r, e := d.s.db.Exec("DELETE FROM docker_pending WHERE daemon=? AND id=?", hash(d.daemonID), p.id)
		if e != nil {
			return false
		}
		n, e := r.RowsAffected()
		if e != nil || n != 1 {
			return false
		}
	}
	uncertain.CompareAndDelete(d.daemonID, p)
	return true
}
