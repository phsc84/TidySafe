package pipeline

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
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
	deferred               map[string]bool // name + reason already journaled (§15.5)
}

const attnIngestStale = "ingest_stale"

// IngestStatus is the agent's state in the status answer.
type IngestStatus struct {
	Running       bool `json:"running"`
	SourceOK      bool `json:"source_ok"`
	Pending       int  `json:"pending"`
	NotDownloaded int  `json:"not_downloaded"`
}

func (d *Daemon) ingestStatus() *IngestStatus {
	if !d.cfg.Policy.Ingest.Enabled {
		return nil
	}
	s := d.ingest
	return &IngestStatus{Running: s.hello, SourceOK: s.sourceOK, Pending: s.pending, NotDownloaded: s.notDownloaded}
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
			d.ingest.pending, d.ingest.notDownloaded = a.Pending, a.NotDownloaded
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

func (d *Daemon) appendIngest(event, fileID string, peer control.Peer, data map[string]any) (journal.Record, error) {
	return d.appendAs(journal.Event{Event: event, Actor: journal.ActorIngest, ActorID: peer.ActorID(), FileID: fileID, Data: data})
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
	if _, err := d.appendIngest("ingest_started", "", peer, map[string]any{"version": a.Version, "source_ok": a.SourceOK}); err != nil {
		return nil, err
	}
	d.ingest.hello, d.ingest.sourceOK = true, a.SourceOK
	p := d.cfg.Policy
	return control.IngestHelloResult{Open: open,
		Config: control.IngestConfig{Inbox: p.Paths.Inbox, Source: p.Ingest.Source, DoneSubdir: p.Ingest.DoneSubdir}}, nil
}

func (d *Daemon) openIngestIntents() ([]control.IngestOpen, error) {
	rows, err := d.ix.DB().Query(`SELECT seq, COALESCE(file_id, ''), json_extract(data, '$.src_name'), json_extract(data, '$.dst_name'),
		json_extract(data, '$.size'), json_extract(data, '$.known') FROM events
		WHERE event = 'ingest_intent' AND seq NOT IN (
			SELECT CAST(json_extract(data, '$.intent_seq') AS INTEGER) FROM events WHERE event = 'ingest_result'
				AND json_extract(data, '$.intent_seq') IS NOT NULL)
		ORDER BY seq LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	open := []control.IngestOpen{}
	for rows.Next() {
		var o control.IngestOpen
		if err := rows.Scan(&o.IntentSeq, &o.FileID, &o.SrcName, &o.DstName, &o.Size, &o.Duplicate); err != nil {
			return nil, err
		}
		open = append(open, o)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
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
	rec, err := d.appendIngest("ingest_intent", a.FileID, peer, map[string]any{
		"src_name": a.SrcName, "size": a.Size, "file_id": a.FileID, "dst_name": a.DstName, "known": known})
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
	err := d.ix.DB().QueryRow(`SELECT root, rel_path FROM files WHERE file_id = ? AND status <> 'gone'`, fileID).Scan(&root, &rel)
	if err != nil || !root.Valid || !rel.Valid {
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
	db := d.ix.DB()
	var fileID, src string
	err := db.QueryRow(`SELECT COALESCE(file_id, ''), json_extract(data, '$.src_name') FROM events
		WHERE seq = ? AND event = 'ingest_intent'`, a.IntentSeq).Scan(&fileID, &src)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, control.Errorf(control.CodeNotFound, "no ingest intent with seq %d", a.IntentSeq)
	}
	if err != nil {
		return nil, err
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM events WHERE seq > ? AND event = 'ingest_result'
		AND json_extract(data, '$.intent_seq') = ?`, a.IntentSeq, a.IntentSeq).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, control.Errorf(control.CodeConflict, "intent %d already has a result", a.IntentSeq)
	}
	data := map[string]any{"intent_seq": a.IntentSeq, "status": a.Status, "dst_name": orNull(a.DstName), "done_path": orNull(a.DonePath), "error": nil}
	if a.Error != "" {
		data["error"] = map[string]any{"code": a.Error}
	}
	rec, err := d.appendIngest("ingest_result", fileID, peer, data)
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
	return map[string]any{"seq": rec.Seq}, nil
}

func orNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ingestDeferred journals a waiting upload once per name and reason (§15.5).
func (d *Daemon) ingestDeferred(a *control.IngestDeferredArgs, peer control.Peer) error {
	key := a.SrcName + "\x00" + a.Reason
	if d.ingest.deferred[key] {
		return nil
	}
	if _, err := d.appendIngest("ingest_deferred", "", peer, map[string]any{"src_name": a.SrcName, "reason": a.Reason}); err != nil {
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
		d.appendEvent("ingest_stopped", "", map[string]any{"reason": "stale"})
	}
	d.ingest.hello = false
	d.setAttention(attnIngestStale, true, "warning", "")
}
