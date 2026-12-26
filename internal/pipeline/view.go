package pipeline

import (
	"database/sql"
	"errors"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/rules"
)

// What the interface reads (§5.2): a snapshot of the worker's state and the read-only index. Both
// answer at once, also while the worker extracts a document.

// View is the worker's state after its last step. It is never changed once published.
type View struct {
	Policy      *config.Policy
	Halted      *HaltState
	KillSwitch  bool // looked up when View is called
	IndexOK     bool
	Started     time.Time // journal and index were checked against each other
	ModelDigest string
	Waiting     int // inbox files deferred in the last scan
	Health      map[string]ComponentHealth
	DiskFreeMB  uint64
	Counts      map[string]int // of the attention items that count something

	Rules         []rules.Rule // of the rules file in force
	Fingerprint   string       // of the last config_loaded (§8.5)
	FingerprintOf config.FingerprintInput
}

// ComponentHealth is the last probe of "llm", "archive" or "disk".
type ComponentHealth struct {
	Known, OK bool
	Detail    string
}

// ErrNoIndex says that the index is being rebuilt, or the daemon is stopping.
var ErrNoIndex = errors.New("pipeline: index not available")

// publish makes the worker's state visible to View. Worker only.
func (d *Daemon) publish() {
	v := &View{Policy: d.cfg.Policy, IndexOK: !d.indexBroken, Started: d.started, ModelDigest: d.modelDigest,
		Health: map[string]ComponentHealth{}, DiskFreeMB: d.diskFreeMB, Fingerprint: d.fingerprint, FingerprintOf: d.fingerprintOf}
	v.Counts = map[string]int{}
	for k, n := range d.attentionCounts {
		v.Counts[k] = n
	}
	if d.halted != nil {
		h := *d.halted
		v.Halted = &h
	}
	if d.run != nil {
		v.Waiting = len(d.run.waiting)
		if d.run.rules != nil {
			v.Rules = d.run.rules.File.Rules
		}
	}
	for c, st := range d.health {
		v.Health[c] = ComponentHealth{Known: st.known, OK: st.ok, Detail: st.detail}
	}
	d.view.Store(v)
}

// View returns the last published state. Any goroutine may call it.
func (d *Daemon) View() View {
	v := *d.view.Load()
	v.KillSwitch = killSwitchPresent(v.Policy.Runtime.KillSwitchFile)
	return v
}

// Read runs fn with the read-only index. Any goroutine may call it. fn must not wait for the
// worker: a reindex waits for fn.
func (d *Daemon) Read(fn func(*sql.DB) error) error {
	d.readMu.RLock()
	defer d.readMu.RUnlock()
	if d.readDB == nil {
		return ErrNoIndex
	}
	return fn(d.readDB)
}

func (d *Daemon) openRead() {
	db, err := index.OpenReadOnly(d.dbPath)
	if err != nil {
		d.log.Error("read-only index not opened", "error", err.Error())
		return
	}
	d.readMu.Lock()
	d.readDB = db
	d.readMu.Unlock()
}

// closeRead waits for running readers. The database files may be renamed afterwards.
func (d *Daemon) closeRead() {
	d.readMu.Lock()
	defer d.readMu.Unlock()
	if d.readDB != nil {
		d.readDB.Close()
		d.readDB = nil
	}
}
