package journal

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/journal/event"
)

// TimeLayout is the record timestamp format (UTC, milliseconds).
const TimeLayout = "2006-01-02T15:04:05.000Z"

// GenesisHash is the prev_hash of record seq 1.
var GenesisHash = strings.Repeat("0", 64)

// Actors (SPEC §15.1).
const (
	ActorDaemon = "daemon"
	ActorUser   = "user"
	ActorIngest = "ingest"
)

// Event is what callers submit. Empty strings become JSON null.
type Event struct {
	RunID   string
	Event   string // empty: that of Data (package event)
	Actor   string
	ActorID string
	FileID  string
	Data    any // must marshal to a JSON object (or be nil)
}

// Record is one journal line (SPEC §15.1).
type Record struct {
	V        int            `json:"v"`
	Seq      int64          `json:"seq"`
	TS       string         `json:"ts"`
	RunID    *string        `json:"run_id"`
	Event    string         `json:"event"`
	Actor    string         `json:"actor"`
	ActorID  *string        `json:"actor_id"`
	FileID   *string        `json:"file_id"`
	Data     map[string]any `json:"data"`
	PrevHash string         `json:"prev_hash"`
	Hash     string         `json:"hash"`
}

var (
	eventNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{1,40}$`)
	hexHashRe   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// build creates a hashed record from an event.
func build(ev Event, seq int64, ts time.Time, prev string) (Record, error) {
	if d, ok := ev.Data.(event.Data); ok && ev.Event == "" {
		ev.Event = d.Event()
	}
	if !eventNameRe.MatchString(ev.Event) {
		return Record{}, fmt.Errorf("invalid event name %q", ev.Event)
	}
	switch ev.Actor {
	case ActorDaemon, ActorUser, ActorIngest:
	default:
		return Record{}, fmt.Errorf("invalid actor %q", ev.Actor)
	}
	if ev.FileID != "" && !hexHashRe.MatchString(ev.FileID) {
		return Record{}, fmt.Errorf("invalid file_id %q", ev.FileID)
	}
	data := map[string]any{}
	if ev.Data != nil {
		g, err := toGeneric(ev.Data)
		if err != nil {
			return Record{}, fmt.Errorf("event data: %w", err)
		}
		m, ok := g.(map[string]any)
		if !ok {
			return Record{}, errors.New("event data must be a JSON object")
		}
		data = m
	}
	rec := Record{
		V: 1, Seq: seq, TS: ts.UTC().Format(TimeLayout),
		RunID: strPtr(ev.RunID), Event: ev.Event, Actor: ev.Actor,
		ActorID: strPtr(ev.ActorID), FileID: strPtr(ev.FileID),
		Data: data, PrevHash: prev,
	}
	h, err := computeHash(rec)
	if err != nil {
		return Record{}, err
	}
	rec.Hash = h
	return rec, nil
}

// computeHash = hex(SHA-256(JCS(record minus "hash"))).
func computeHash(rec Record) (string, error) {
	g, err := toGeneric(rec)
	if err != nil {
		return "", err
	}
	m := g.(map[string]any)
	delete(m, "hash")
	enc, err := EncodeJCS(m)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(enc)
	return hex.EncodeToString(sum[:]), nil
}

// encodeLine returns the canonical line for rec, including the trailing newline.
func encodeLine(rec Record) ([]byte, error) {
	b, err := Canonicalize(rec)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// parseLine strictly parses one line (without newline). It checks that the line is in
// canonical form and that the stored hash matches the content.
func parseLine(line []byte) (Record, error) {
	g, err := decodeGeneric(line)
	if err != nil {
		return Record{}, fmt.Errorf("not JSON: %w", err)
	}
	canon, err := EncodeJCS(g)
	if err != nil {
		return Record{}, err
	}
	if string(canon) != string(line) {
		return Record{}, errors.New("line is not in canonical form")
	}
	m, ok := g.(map[string]any)
	if !ok {
		return Record{}, errors.New("line is not an object")
	}
	want := []string{"v", "seq", "ts", "run_id", "event", "actor", "actor_id", "file_id", "data", "prev_hash", "hash"}
	if len(m) != len(want) {
		return Record{}, errors.New("unexpected set of fields")
	}
	for _, k := range want {
		if _, ok := m[k]; !ok {
			return Record{}, fmt.Errorf("missing field %q", k)
		}
	}
	var rec Record
	dec := json.NewDecoder(strings.NewReader(string(line)))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&rec); err != nil {
		return Record{}, fmt.Errorf("decode: %w", err)
	}
	if rec.V != 1 || rec.Seq < 1 || !hexHashRe.MatchString(rec.Hash) || !hexHashRe.MatchString(rec.PrevHash) {
		return Record{}, errors.New("invalid header fields")
	}
	if _, err := time.Parse(TimeLayout, rec.TS); err != nil {
		return Record{}, fmt.Errorf("invalid ts: %w", err)
	}
	if rec.Data == nil {
		return Record{}, errors.New("data must be an object")
	}
	delete(m, "hash")
	enc, err := EncodeJCS(m)
	if err != nil {
		return Record{}, err
	}
	sum := sha256.Sum256(enc)
	if hex.EncodeToString(sum[:]) != rec.Hash {
		return Record{}, errors.New("hash mismatch")
	}
	return rec, nil
}
