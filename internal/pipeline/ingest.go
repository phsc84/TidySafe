package pipeline

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
)

// The daemon's side of the ingest agent (§17.1, §22.4). The agent copies uploads into the inbox;
// the daemon journals each step before it happens (I7, I16) and notices when the agent is gone.

// ingestState is worker-owned and not persistent: after a restart the agent says hello again.
type ingestState struct {
	hello                  bool      // the agent has said hello to this daemon
	lastSign               time.Time // last command of the agent; before the first one, the start
	sourceOK               bool
	pending, notDownloaded int
	notDownloadedSince     time.Time
	left                   int  // uploads the agent does not take over (C223)
	blocked                bool // the agent cannot take over anything
	blockedSince           time.Time
	beat                   bool            // a heartbeat has come since the start: the values above are known
	deferred               map[string]bool // name + reason already journaled (§15.5)
}

const (
	attnIngestStale   = "ingest_stale"
	attnIngestBlocked = "ingest_blocked"
)

// IngestStatus is the agent's state in the status answer.
type IngestStatus struct {
	Running       bool `json:"running"`
	SourceOK      bool `json:"source_ok"`
	Pending       int  `json:"pending"`
	NotDownloaded int  `json:"not_downloaded"`
	Left          int  `json:"left"`
	Blocked       bool `json:"blocked"`
}

func (d *Daemon) ingestStatus() *IngestStatus {
	if !d.cfg.Policy.Ingest.Enabled {
		return nil
	}
	s := d.ingest
	return &IngestStatus{Running: s.hello, SourceOK: s.sourceOK, Pending: s.pending, NotDownloaded: s.notDownloaded, Left: s.left, Blocked: s.blocked}
}

// ingestCommand returns the worker step for a command of the agent.
func (d *Daemon) ingestCommand(c control.Command) (func() (any, error), error) {
	var step func() (any, error)
	switch a := c.Args.(type) {
	case *control.IngestHelloArgs:
		step = func() (any, error) { return d.ingestHello(a, c.Peer) }
	case *control.IngestIntentArgs:
		step = func() (any, error) { return d.ingestIntent(a, c.Peer) }
	case *control.IngestResultArgs:
		step = func() (any, error) { return d.ingestResult(a, c.Peer) }
	case *control.IngestDeferredArgs:
		step = func() (any, error) { return nil, d.ingestDeferred(a, c.Peer) }
	case *control.IngestHeartbeatArgs:
		step = func() (any, error) {
			if a.NotDownloaded > 0 && d.ingest.notDownloaded == 0 {
				d.ingest.notDownloadedSince = d.clk.Now()
			}
			if a.Blocked && !d.ingest.blocked {
				d.ingest.blockedSince = d.clk.Now()
			}
			d.ingest.pending, d.ingest.notDownloaded = a.Pending, a.NotDownloaded
			d.ingest.left, d.ingest.blocked, d.ingest.beat = a.Left, a.Blocked, true
			return control.IngestHeartbeatResult{Hello: !d.ingest.hello, Discard: d.uploadsToDiscard()}, nil
		}
	case *control.IngestDiscardedArgs:
		step = func() (any, error) { return nil, d.ingestDiscarded(a, c.Peer) }
	default:
		return nil, control.Errorf(control.CodeBadRequest, "%s needs arguments", c.Name)
	}
	return func() (any, error) {
		if !d.cfg.Policy.Ingest.Enabled {
			return nil, control.Errorf(control.CodeConflict, "ingest is disabled in the policy")
		}
		d.ingest.lastSign = d.clk.Now()
		if !d.indexBroken && d.attentionActive(attnIngestStale) {
			d.setAttention(attnIngestStale, false, "warning", "")
		}
		return step()
	}, nil
}

// ingestGate refuses new work while halted or under the kill switch (I16).
func (d *Daemon) ingestGate() error {
	d.checkKillSwitch()
	switch {
	case d.halted != nil:
		return control.Errorf(control.CodeHalted, "daemon is halted (%s)", d.halted.Reason)
	case d.killSwitch:
		return control.Errorf(control.CodeKillSwitch, "the kill-switch file is present")
	}
	return nil
}

func (d *Daemon) appendIngest(fileID string, peer control.Peer, data event.Data) (journal.Record, error) {
	return d.appendAs(journal.Event{Actor: journal.ActorIngest, ActorID: peer.ActorID(), FileID: fileID, Data: data})
}

// ingestHello registers the agent and returns the intents it has to reconcile.
func (d *Daemon) ingestHello(a *control.IngestHelloArgs, peer control.Peer) (any, error) {
	if err := d.ingestGate(); err != nil {
		return nil, err
	}
	open, err := d.openIngestIntents()
	if err != nil {
		return nil, err
	}
	if _, err := d.appendIngest("", peer, event.IngestStarted{Version: a.Version, SourceOK: a.SourceOK}); err != nil {
		return nil, err
	}
	d.ingest.hello, d.ingest.sourceOK = true, a.SourceOK
	p := d.cfg.Policy
	return control.IngestHelloResult{Open: open,
		Config: control.IngestConfig{Inbox: p.Paths.Inbox, Source: p.Ingest.Source, DoneSubdir: p.Ingest.DoneSubdir}}, nil
}

func (d *Daemon) openIngestIntents() ([]control.IngestOpen, error) {
	open := []control.IngestOpen{}
	err := d.rows(`SELECT seq, COALESCE(file_id, ''), json_extract(data, '$.src_name'), json_extract(data, '$.dst_name'),
		json_extract(data, '$.size'), json_extract(data, '$.known') FROM events
		WHERE event = 'ingest_intent' AND seq NOT IN (
			SELECT CAST(json_extract(data, '$.intent_seq') AS INTEGER) FROM events WHERE event = 'ingest_result'
				AND json_extract(data, '$.intent_seq') IS NOT NULL)
		ORDER BY seq LIMIT 500`, nil, func(scan func(...any) error) error {
		var o control.IngestOpen
		err := scan(&o.IntentSeq, &o.FileID, &o.SrcName, &o.DstName, &o.Size, &o.Duplicate)
		open = append(open, o)
		return err
	})
	if err != nil {
		return nil, err
	}
	for i := range open {
		open[i].Known = d.ingestKnown(open[i].FileID, open[i].Size)
	}
	return open, nil
}

// ingestIntent journals that the agent is about to take a file (I7).
func (d *Daemon) ingestIntent(a *control.IngestIntentArgs, peer control.Peer) (any, error) {
	if err := d.ingestGate(); err != nil {
		return nil, err
	}
	if !d.ingest.hello {
		return nil, control.Errorf(control.CodeConflict, "ingest_hello first")
	}
	known := d.ingestKnown(a.FileID, a.Size)
	rec, err := d.appendIngest(a.FileID, peer, event.IngestIntent{SrcName: a.SrcName, Size: a.Size, FileID: a.FileID, DstName: a.DstName, Known: known})
	if err != nil {
		return nil, err
	}
	if err := d.ingestGate(); err != nil { // the index refused the record: fail closed
		return nil, err
	}
	return control.IngestIntentResult{Accepted: true, IntentSeq: rec.Seq, Known: known}, nil
}

// ingestKnown reports whether TidySafe holds a file with this content. The agent does not copy a
// known file, so the index alone is not enough: the file must still be where the index says and
// have this content. In doubt it is copied, and the duplicate flow deals with it (§11).
func (d *Daemon) ingestKnown(fileID string, size int64) bool {
	var root, rel sql.NullString
	if !d.row(`SELECT root, rel_path FROM files WHERE file_id = ? AND status <> 'gone'`, []any{fileID}, &root, &rel) || !root.Valid || !rel.Valid {
		return false
	}
	dir, ok := d.run.exec.Roots[root.String]
	if !ok {
		return false
	}
	path := filepath.Join(dir, filepath.FromSlash(rel.String))
	info, err := fsx.Lstat(path)
	if err != nil || !info.Regular() || info.Identity.Size != size {
		return false
	}
	sum, err := executor.FileSHA256(path)
	return err == nil && sum == fileID
}

// ingestResult journals the outcome of an intent. It is accepted while halted too: it reports
// what has already happened.
func (d *Daemon) ingestResult(a *control.IngestResultArgs, peer control.Peer) (any, error) {
	if d.indexBroken {
		return nil, control.Errorf(control.CodeHalted, "the index is not available; the intent stays open")
	}
	var fileID, src string
	var size int64
	found, err := d.find(`SELECT COALESCE(file_id, ''), json_extract(data, '$.src_name'), json_extract(data, '$.size') FROM events
		WHERE seq = ? AND event = 'ingest_intent'`, []any{a.IntentSeq}, &fileID, &src, &size)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, control.Errorf(control.CodeNotFound, "no ingest intent with seq %d", a.IntentSeq)
	}
	var n int
	if _, err := d.find(`SELECT COUNT(*) FROM events WHERE seq > ? AND event = 'ingest_result'
		AND json_extract(data, '$.intent_seq') = ?`, []any{a.IntentSeq, a.IntentSeq}, &n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, control.Errorf(control.CodeConflict, "intent %d already has a result", a.IntentSeq)
	}
	data := event.IngestResult{IntentSeq: a.IntentSeq, Status: a.Status, DstName: orNull(a.DstName), DonePath: orNull(a.DonePath)}
	if a.Error != "" {
		data.Error = &event.Failure{Code: a.Error}
	}
	rec, err := d.appendIngest(fileID, peer, data)
	if err != nil {
		return nil, err
	}
	if a.DonePath != "" { // the upload left the folder: a later file of that name is new
		for k := range d.ingest.deferred {
			if strings.HasPrefix(k, src+"\x00") {
				delete(d.ingest.deferred, k)
			}
		}
	}
	if a.Status == control.IngestOK && a.DstName != "" {
		d.delivered(a.DstName, size)
	}
	return map[string]any{"seq": rec.Seq}, nil
}

// delivered lets the worker read a file of the agent at once (C226): the agent has compared its copy with the
// upload and given it its name in one step, so there is nothing to wait for. During a scan the next one
// follows it.
func (d *Daemon) delivered(name string, size int64) {
	info, err := fsx.Lstat(filepath.Join(d.cfg.Policy.Paths.Inbox, name))
	if err != nil || !info.Regular() || info.Identity.Size != size {
		return // it waits like any other file
	}
	d.run.tracker.Trust(name, info.Identity)
	select {
	case d.again <- struct{}{}:
	default: // one is due already
	}
}

func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ingestDeferred journals a waiting upload once per name and reason (§15.5).
func (d *Daemon) ingestDeferred(a *control.IngestDeferredArgs, peer control.Peer) error {
	key := a.SrcName + "\x00" + a.Reason
	if d.ingest.deferred[key] {
		return nil
	}
	if _, err := d.appendIngest("", peer, event.IngestDeferred{SrcName: a.SrcName, Reason: a.Reason}); err != nil {
		return err
	}
	d.ingest.deferred[key] = true
	return nil
}

// ingestTick notices that the agent is silent for longer than ingest.stale_after: ingest_stopped
// if it was running, and the attention item ingest_stale (§19.3).
func (d *Daemon) ingestTick() {
	if d.journalBroken || d.indexBroken {
		return
	}
	now, in := d.clk.Now(), d.cfg.Policy.Ingest
	d.ingestBlockedTick(now, in)
	active := d.attentionActive(attnIngestStale)
	if !in.Enabled {
		d.ingest.lastSign, d.ingest.hello = now, false
		if active {
			d.setAttention(attnIngestStale, false, "warning", "")
		}
		return
	}
	if active || now.Sub(d.ingest.lastSign) <= in.StaleAfter.D() {
		return
	}
	if one[string](d, `SELECT value FROM meta WHERE key = 'ingest_state'`) == "running" {
		d.appendEvent("", event.IngestStopped{Reason: "stale"})
	}
	d.ingest.hello = false
	d.setAttention(attnIngestStale, true, "warning", "")
}

// ingestBlockedTick raises ingest_blocked if the agent is there, but has not been able to take over
// anything for longer than ingest.stale_after: it cannot read the upload folder, does not reach the inbox,
// or works with other folders than the daemon (C223). After a start the item stays until the agent has said
// how it is.
func (d *Daemon) ingestBlockedTick(now time.Time, in config.Ingest) {
	if in.Enabled && !d.ingest.beat {
		return
	}
	blocked, active := in.Enabled && d.ingest.blocked, d.attentionActive(attnIngestBlocked)
	switch {
	case blocked && !active && now.Sub(d.ingest.blockedSince) > in.StaleAfter.D():
		d.setAttention(attnIngestBlocked, true, "warning", "")
	case !blocked && active:
		d.setAttention(attnIngestBlocked, false, "warning", "")
	}
}

// ingestWait answers the agent, which has nothing to do until its next look: at the latest after max, at once
// if the user asks for a look (C236).
func (d *Daemon) ingestWait(ctx context.Context, max time.Duration) control.IngestWaitResult {
	t := time.NewTimer(max)
	defer t.Stop()
	select {
	case <-d.look:
		return control.IngestWaitResult{Look: true}
	case <-t.C:
	case <-ctx.Done():
	case <-d.ctx.Done():
	}
	return control.IngestWaitResult{}
}

// LookForUploads asks the ingest agent to look into the upload folder now (C236). It moves nothing. false:
// uploads are switched off. Any goroutine may call it.
func (d *Daemon) LookForUploads() bool {
	if !d.policyInForce().Ingest.Enabled {
		return false
	}
	select {
	case d.look <- struct{}{}:
	default: // the agent has not come for the last one yet
	}
	return true
}
