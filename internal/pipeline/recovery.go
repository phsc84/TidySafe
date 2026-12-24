package pipeline

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/journal"
)

// The connection between worker and executor: what may move, and which moves have no result yet (§12.3, §12.5).

// gate is the executor's step-1 check: halted or kill switch (§12.3).
func (d *Daemon) gate() string {
	switch {
	case d.halted != nil:
		return executor.ReasonHalted
	case killSwitchPresent(d.cfg.Policy.Runtime.KillSwitchFile):
		return executor.ReasonKillSwitch
	}
	return ""
}

func (d *Daemon) appendForExecutor(ev journal.Event) (journal.Record, error) {
	if ev.Actor == journal.ActorDaemon {
		ev.RunID = d.currentRun
	}
	return d.appendAs(ev)
}

// recentMoves seeds the rate limiter: ok results of rate-limited ops within the last hour (§12.4).
func (d *Daemon) recentMoves() ([]time.Time, error) {
	now := d.clk.Now().UTC()
	var out []time.Time
	err := d.rows(`SELECT ts FROM events WHERE event = 'action_result' AND ts >= ? AND ts <= ?
		AND json_extract(data, '$.status') = 'ok' AND json_extract(data, '$.op') IN ('file', 'to_review', 'to_duplicates')`, []any{now.Add(-time.Hour).Format(journal.TimeLayout), now.Format(journal.TimeLayout)}, func(scan func(...any) error) error {
		var ts string
		if err := scan(&ts); err != nil {
			return err
		}
		t, err := time.Parse(journal.TimeLayout, ts)
		out = append(out, t)
		return err
	})
	return out, err
}

// seedRate tells the rate limiter the moves of the last hour from before the start: once, as soon as the
// index can be read, also while the daemon is halted (C182).
func (d *Daemon) seedRate() {
	if d.run == nil || d.run.seeded || d.indexBroken || d.journalBroken {
		return
	}
	moves, err := d.recentMoves()
	if err != nil {
		return // halted
	}
	d.run.exec.Rate.Seed(moves)
	d.run.seeded = true
}

// unfinishedMoves are the intents without a result (§12.5).
func (d *Daemon) unfinishedMoves() ([]executor.Intent, error) {
	var recs []journal.Record
	err := d.rows(`SELECT seq, actor, COALESCE(actor_id, ''), COALESCE(file_id, ''), data FROM events
		WHERE event = 'action_intent' AND seq NOT IN (SELECT CAST(json_extract(data, '$.intent_seq') AS INTEGER) FROM events
			WHERE event = 'action_result' AND json_extract(data, '$.intent_seq') IS NOT NULL) ORDER BY seq`, nil, func(scan func(...any) error) error {
		r := journal.Record{Event: "action_intent", FileID: new(string), ActorID: new(string)}
		var data string
		if err := scan(&r.Seq, &r.Actor, r.ActorID, r.FileID, &data); err != nil {
			return err
		}
		dec := json.NewDecoder(strings.NewReader(data))
		dec.UseNumber()
		recs = append(recs, r)
		return dec.Decode(&recs[len(recs)-1].Data)
	})
	if err != nil {
		return nil, err
	}
	return executor.PendingIntents(recs)
}

// recover runs §12.5 for every intent without a result (read from the index). If it cannot tell what
// became of one, the daemon halts: nothing moves while a move is unfinished (I7).
func (d *Daemon) recover() {
	pending, err := d.unfinishedMoves()
	if err != nil {
		d.halt(HaltRecoveryFailed, errorCode(err))
		return
	}
	if len(pending) == 0 {
		return
	}
	if err := d.run.exec.CheckVolume(); err != nil { // without the disk every file is missing
		d.halt(HaltRecoveryFailed, "archive_unavailable")
		return
	}
	results, err := d.run.exec.Recover(pending)
	for _, r := range results {
		d.log.Info("recovered intent", "intent_seq", r.Intent.Seq, "status", r.Status)
		if r.Intent.Op == executor.OpPurge && r.Status == executor.StatusRecoveredOK {
			d.dropCache(r.Intent.FileID) // as after a purge that was not broken off (§12.8)
		}
	}
	switch {
	case err == nil:
	case !errors.Is(err, executor.ErrRecoveryHalt):
		d.halt(HaltRecoveryFailed, errorCode(err))
	case strings.Contains(err.Error(), executor.StatusRecoveredConflict):
		d.halt(HaltRecoveryConflict, err.Error())
	default:
		d.halt(HaltRecoveryMissing, err.Error())
	}
}

// move runs the executor. A verification failure halts (§12.3 step 9) and yields an empty status; a move
// without a result halts, too (step 8).
func (d *Daemon) move(req executor.MoveRequest) (executor.MoveResult, error) {
	res, err := d.run.exec.Move(req)
	d.checkMove()
	if errors.Is(err, executor.ErrVerify) {
		d.halt(HaltRecoveryConflict, "verify_failed")
		return executor.MoveResult{}, nil
	}
	return res, err
}
