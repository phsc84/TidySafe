// Package index is the SQLite projection of the journal (SPEC §16). The index is a pure
// function of the journal: Apply projects one record in one transaction together with
// meta.last_seq/last_hash, and Rebuild replays the whole journal into a fresh database
// (`tidysafe reindex`). Nothing here reads the clock or the filesystem outside the database,
// so a replay always yields the same tables as the live index.
package index

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	_ "modernc.org/sqlite" // pure-Go SQLite (§4.5), no cgo

	"github.com/phsc84/tidysafe/internal/journal"
)

//go:embed migrations/*.sql
var migrations embed.FS

// SchemaVersion is the highest migration this binary knows.
const SchemaVersion = 3

// projection is the version of how the events change the tables. An index made with another one is built
// again from the journal at the next start (renew), so that a corrected projection counts for what is in
// the index already, too.
const projection = "2"

var (
	// ErrOutOfOrder: the record is not the successor of meta.last_seq/last_hash. The caller
	// halts (chain_mismatch, §15.4) or, when replaying, skips records the index already has.
	ErrOutOfOrder = errors.New("index: record out of order")
	// ErrSchema: the database has a schema newer than this binary.
	ErrSchema = errors.New("index: unknown schema version")
)

// Index is the single write connection, owned by the worker (§5.2, §16.1).
type Index struct {
	db   *sql.DB
	path string
}

// Option adjusts Open; only tests use them.
type Option func(*options)

type options struct{ driver, synchronous string }

// WithDriver opens the index with another SQL driver: SQLite with steps that fail (internal/testutil/faultdb).
func WithDriver(name string) Option { return func(o *options) { o.driver = name } }

// withSynchronousOff speeds up tests that apply thousands of records. Never used in production:
// the daemon always runs with synchronous=FULL (§16.1).
func withSynchronousOff() Option { return func(o *options) { o.synchronous = "OFF" } }

func dsn(path string, readOnly bool, sync string) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(ON)")
	if readOnly {
		q.Add("mode", "ro")
	} else {
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous("+sync+")")
	}
	return "file:" + uriPath(path) + "?" + q.Encode()
}

// uriPath turns a filesystem path into the path part of an SQLite file: URI: forward slashes,
// and the characters that end or escape a URI path (%, ?, #) percent-encoded.
func uriPath(p string) string {
	p = filepath.ToSlash(p)
	return strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(p)
}

// Open opens (and creates or migrates) the index at path with the settings of §16.1.
func Open(path string, opts ...Option) (*Index, error) {
	o := options{driver: "sqlite", synchronous: "FULL"}
	for _, f := range opts {
		f(&o)
	}
	db, err := sql.Open(o.driver, dsn(path, false, o.synchronous))
	if err != nil {
		return nil, fmt.Errorf("index: %w", err)
	}
	db.SetMaxOpenConns(1) // one writer (§16.1)
	ix := &Index{db: db, path: path}
	if err := ix.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return ix, nil
}

// OpenReadOnly opens a read-only pool for the UI and control goroutines (§5.2, §16.1).
func OpenReadOnly(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn(path, true, ""))
	if err != nil {
		return nil, fmt.Errorf("index: %w", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("index: %w", err)
	}
	return db, nil
}

// Close closes the write connection.
func (ix *Index) Close() error { return ix.db.Close() }

// DB exposes the write connection for queries by the worker (it is the only writer).
func (ix *Index) DB() *sql.DB { return ix.db }

func (ix *Index) migrate() error {
	if _, err := ix.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("index: %w", err)
	}
	var cur int
	if err := ix.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&cur); err != nil {
		return fmt.Errorf("index: %w", err)
	}
	if cur > SchemaVersion {
		return fmt.Errorf("%w: %d > %d", ErrSchema, cur, SchemaVersion)
	}
	for v := cur + 1; v <= SchemaVersion; v++ {
		body, err := migrations.ReadFile(fmt.Sprintf("migrations/%04d.sql", v))
		if err != nil {
			return fmt.Errorf("index: %w", err)
		}
		tx, err := ix.db.Begin()
		if err != nil {
			return fmt.Errorf("index: %w", err)
		}
		// applied_at is a constant marker, not the clock: the index stays a pure function of
		// the journal, so a rebuilt database is identical to the live one.
		_, err = tx.Exec(string(body))
		if err == nil {
			_, err = tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (?, 'migration')`, v)
		}
		if err != nil {
			tx.Rollback()
			return fmt.Errorf("index: migration %04d: %w", v, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("index: %w", err)
		}
	}
	if seq, _, err := ix.Tail(); err != nil || seq > 0 {
		return err
	}
	return ix.setProjection(ix.db) // nothing is in it yet
}

// Tail returns meta.last_seq and meta.last_hash (0 and "" for an empty index).
func (ix *Index) Tail() (int64, string, error) {
	return tailOf(context.Background(), ix.db)
}

type queryer interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

func tailOf(ctx context.Context, q queryer) (int64, string, error) {
	seqStr, err := metaGet(ctx, q, "last_seq")
	if err != nil {
		return 0, "", err
	}
	hash, err := metaGet(ctx, q, "last_hash")
	if err != nil {
		return 0, "", err
	}
	if seqStr == "" {
		return 0, "", nil
	}
	seq, err := strconv.ParseInt(seqStr, 10, 64)
	if err != nil {
		return 0, "", fmt.Errorf("index: meta.last_seq %q: %w", seqStr, err)
	}
	return seq, hash, nil
}

func metaGet(ctx context.Context, q queryer, key string) (string, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("index: meta %s: %w", key, err)
	}
	return v, nil
}

// Apply projects one record (§16.3) in one transaction with meta.last_seq/last_hash. The record
// must be the successor of the current tail (seq and prev_hash); otherwise ErrOutOfOrder.
func (ix *Index) Apply(rec journal.Record) error { return ix.ApplyAll([]journal.Record{rec}) }

// ApplyAll projects successive records in one transaction: all of them or none. Replaying a journal is
// far faster this way than record by record.
func (ix *Index) ApplyAll(recs []journal.Record) error {
	ctx := context.Background()
	tx, err := ix.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("index: %w", err)
	}
	defer tx.Rollback()
	for _, rec := range recs {
		if err := applyRecord(ctx, tx, rec); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("index: %w", err)
	}
	return nil
}

func applyRecord(ctx context.Context, tx *sql.Tx, rec journal.Record) error {
	seq, hash, err := tailOf(ctx, tx)
	if err != nil {
		return err
	}
	wantPrev := hash
	if seq == 0 {
		wantPrev = journal.GenesisHash
	}
	if rec.Seq != seq+1 || rec.PrevHash != wantPrev {
		return fmt.Errorf("%w: index tail seq %d, record seq %d", ErrOutOfOrder, seq, rec.Seq)
	}
	p := &projector{ctx: ctx, tx: tx, rec: rec}
	if err := p.apply(); err != nil {
		return fmt.Errorf("index: seq %d (%s): %w", rec.Seq, rec.Event, err)
	}
	if err := p.setMeta("last_seq", strconv.FormatInt(rec.Seq, 10)); err != nil {
		return err
	}
	return p.setMeta("last_hash", rec.Hash)
}
