//go:build !android && !ios

package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// storeLease is the on-disk ownership record for a daemon data
// directory. Ownership itself is enforced by an OS file lock on a
// separate permanent lock file (daemon.lock) held for the lifetime of
// the owning Manager: the kernel releases it when the process exits,
// including SIGKILL, so no PID-reuse or stale-replace race can grant
// two live processes the same store. The lock file is never written or
// truncated. daemon.lease carries the human-readable pid/timestamp and
// lets a new daemon respect a live lease left by an older binary that
// only used daemon.lease.
type storeLease struct {
	Pid int       `json:"pid"`
	At  time.Time `json:"at"`
}

func leasePath(dir string) string { return filepath.Join(dir, "daemon.lease") }
func lockPath(dir string) string  { return filepath.Join(dir, "daemon.lock") }

// heldLeases tracks leases owned by this process, so two managers in
// one process (tests, embedded daemons) cannot both claim the same
// directory even on platforms where lock semantics might allow it.
var heldLeases sync.Map

// acquireStoreLease claims dir for this process. The lock file stays
// on disk between owners (removing it would race a new owner locking
// the old inode); only the held lock grants ownership.
func acquireStoreLease(dir string) (owned bool, release func(), err error) {
	lp := lockPath(dir)
	if _, busy := heldLeases.LoadOrStore(lp, true); busy {
		return false, func() {}, nil
	}
	fail := func(e error) (bool, func(), error) {
		heldLeases.Delete(lp)
		return false, func() {}, e
	}
	if active, err := legacyLeaseActive(dir); err != nil {
		return fail(err)
	} else if active {
		heldLeases.Delete(lp)
		return false, func() {}, nil
	}
	f, locked, err := lockLeaseFile(lp)
	if err != nil {
		return fail(fmt.Errorf("acquire store lease: %w", err))
	}
	if !locked {
		heldLeases.Delete(lp)
		return false, func() {}, nil
	}
	// Recheck after taking the lock: an older daemon (which does not
	// know about daemon.lock) could have claimed daemon.lease between
	// the first check and the lock.
	if active, err := legacyLeaseActive(dir); err != nil {
		unlockLeaseFile(f)
		return fail(err)
	} else if active {
		unlockLeaseFile(f)
		heldLeases.Delete(lp)
		return false, func() {}, nil
	}
	body, err := json.Marshal(storeLease{Pid: os.Getpid(), At: time.Now()})
	if err != nil {
		unlockLeaseFile(f)
		return fail(err)
	}
	if err := writeFileAtomicMode(dir, "daemon.lease", body, 0o600); err != nil {
		unlockLeaseFile(f)
		return fail(fmt.Errorf("write store lease: %w", err))
	}
	released := false
	return true, func() {
		if released {
			return
		}
		released = true
		defer heldLeases.Delete(lp)
		// Remove metadata while still holding the lock so a successor
		// cannot observe our old pid or lose its own metadata.
		_ = os.Remove(leasePath(dir))
		unlockLeaseFile(f)
	}, nil
}

// legacyLeaseActive reports whether dir has a readable daemon.lease
// naming another live process. Symlinks and other non-regular entries
// fail closed so a lease path can never redirect reads or writes to an
// unrelated file.
func legacyLeaseActive(dir string) (bool, error) {
	path := leasePath(dir)
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() {
		return false, fmt.Errorf("daemon lease %s is not a regular file", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	var cur storeLease
	if json.Unmarshal(raw, &cur) != nil || cur.Pid <= 0 || cur.Pid == os.Getpid() {
		return false, nil
	}
	return processAlive(cur.Pid), nil
}

// LeaseError reports why this manager does not own the startup data
// directory lease (nil when it owns it or reconciliation was not
// requested). Production entry points refuse to start when non-nil.
func (m *Manager) LeaseError() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.leaseErr
}

var errStoreLeaseBusy = errors.New("daemon data directory is already owned by another running daemon")

func leaseBusyError(dir string) error {
	return fmt.Errorf("%w: %s", errStoreLeaseBusy, dir)
}
