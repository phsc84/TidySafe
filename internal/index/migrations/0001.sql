-- Migration 0001 (SPEC §16.2). schema_migrations is created by the migrator itself.
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
-- keys: last_seq, last_hash, last_seen_seq, last_seen_at, fingerprint, refs_version

CREATE TABLE files (
  file_id TEXT PRIMARY KEY, first_seen TEXT NOT NULL, original_name TEXT NOT NULL, type TEXT,
  status TEXT NOT NULL CHECK (status IN ('inbox','review','archived','duplicate','blocked','gone')),
  root TEXT, rel_path TEXT, category TEXT, issuer TEXT, issuer_text TEXT, doc_date TEXT, method TEXT,
  dir_pattern TEXT, name_pattern TEXT,
  archived_seq INTEGER, last_seq INTEGER NOT NULL);
CREATE INDEX idx_files_status ON files(status);
CREATE UNIQUE INDEX idx_files_loc ON files(root, rel_path) WHERE root IS NOT NULL;

CREATE TABLE events (
  seq INTEGER PRIMARY KEY, ts TEXT NOT NULL, run_id TEXT, event TEXT NOT NULL,
  actor TEXT NOT NULL, actor_id TEXT, file_id TEXT, data TEXT NOT NULL,
  notable INTEGER NOT NULL DEFAULT 0);
CREATE INDEX idx_events_file ON events(file_id);
CREATE INDEX idx_events_ts ON events(ts);
CREATE INDEX idx_events_notable ON events(notable, seq);

CREATE TABLE review_items (
  id TEXT PRIMARY KEY, file_id TEXT NOT NULL, rel_path TEXT, created_seq INTEGER NOT NULL,
  created_at TEXT NOT NULL, reason TEXT NOT NULL, fields TEXT, proposal_json TEXT,
  status TEXT NOT NULL CHECK (status IN ('open','resolved','unfiled','vanished')),
  virtual INTEGER NOT NULL DEFAULT 0, version INTEGER NOT NULL DEFAULT 1,
  resolved_at TEXT, resolved_by TEXT, resolution_json TEXT);
CREATE INDEX idx_review_status ON review_items(status, created_at);

CREATE TABLE attention (
  kind TEXT PRIMARY KEY, severity TEXT NOT NULL, since TEXT NOT NULL, detail TEXT, seq INTEGER NOT NULL);
CREATE TABLE sender_keys (file_id TEXT NOT NULL, kind TEXT NOT NULL CHECK (kind IN ('qr_iban','iban','account','client')),
  hash TEXT NOT NULL, PRIMARY KEY (file_id, kind));
CREATE INDEX idx_sender_keys ON sender_keys(kind, hash);
CREATE INDEX idx_files_ref ON files(status, method, issuer_text);
CREATE TABLE rule_hits (rule_id TEXT PRIMARY KEY, hits INTEGER NOT NULL, last_hit TEXT);
CREATE TABLE approvals (issuer_cf TEXT, category TEXT, count INTEGER NOT NULL, PRIMARY KEY (issuer_cf, category));
CREATE TABLE dryrun_memo (file_id TEXT, fingerprint TEXT, refs_version INTEGER, decision_json TEXT NOT NULL, seq INTEGER,
  PRIMARY KEY (file_id, fingerprint, refs_version));
CREATE TABLE stats_daily (day TEXT, key TEXT, value INTEGER, PRIMARY KEY (day, key));
