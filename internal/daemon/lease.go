//go:build !android && !ios

package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// storeLease is the on-disk ownership record for a daemon data
// directory. Only the process holding the lease may reconcile stored
// session metadata at startup, so a second daemon on the same store
// can never rewrite another live instance's sessions.
type storeLease struct {
	Pid int       `json:"pid"`
	At  time.Time `json:"at"`
}

func leasePath(dir string) string { return filepath.Join(dir, "daemon.lease") }

// heldLeases tracks leases owned by this process, so two managers in
// one process (tests, embedded daemons) cannot both claim the same
// directory even though they share a PID.
var heldLeases sync.Map

// acquireStoreLease claims dir for this process. A lease held by
// another live process is respected (owned=false) so a concurrent
// daemon keeps its sessions untouched; stale or unreadable leases are
// replaced atomically.
func acquireStoreLease(dir string) (owned bool, release func()) {
	path := leasePath(dir)
	if _, busy := heldLeases.LoadOrStore(path, true); busy {
		return false, func() {}
	}
	fail := func() (bool, func()) {
		heldLeases.Delete(path)
		return false, func() {}
	}
	body, err := json.Marshal(storeLease{Pid: os.Getpid(), At: time.Now()})
	if err != nil {
		return fail()
	}
	// Claim with an exclusive create first; an existing lease is only
	// replaced when its owner is gone.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, werr := f.Write(body)
		cerr := f.Close()
		if werr != nil || cerr != nil {
			_ = os.Remove(path)
			return fail()
		}
		return true, releaseFunc(path)
	}
	if !errors.Is(err, os.ErrExist) {
		return fail()
	}
	raw, rerr := os.ReadFile(path)
	if rerr == nil {
		var cur storeLease
		if json.Unmarshal(raw, &cur) == nil && cur.Pid > 0 && cur.Pid != os.Getpid() && processAlive(cur.Pid) {
			return fail()
		}
	} else if !errors.Is(rerr, os.ErrNotExist) {
		return fail()
	}
	if err := writeFileAtomicMode(dir, "daemon.lease", body, 0o600); err != nil {
		return fail()
	}
	return true, releaseFunc(path)
}

// releaseFunc drops only the lease this process still owns.
func releaseFunc(path string) func() {
	return func() {
		defer heldLeases.Delete(path)
		raw, err := os.ReadFile(path)
		if err != nil {
			return
		}
		var cur storeLease
		if json.Unmarshal(raw, &cur) != nil || cur.Pid != os.Getpid() {
			return
		}
		_ = os.Remove(path)
	}
}
