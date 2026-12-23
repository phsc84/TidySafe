-- The trash (C143). SQLite cannot change a CHECK, so review_items is made anew with the status trashed.
CREATE TABLE review_items_new (
  id TEXT PRIMARY KEY, file_id TEXT NOT NULL, rel_path TEXT, created_seq INTEGER NOT NULL,
  created_at TEXT NOT NULL, reason TEXT NOT NULL, fields TEXT, proposal_json TEXT,
  status TEXT NOT NULL CHECK (status IN ('open','resolved','unfiled','vanished','trashed')),
  virtual INTEGER NOT NULL DEFAULT 0, version INTEGER NOT NULL DEFAULT 1,
  resolved_at TEXT, resolved_by TEXT, resolution_json TEXT);
INSERT INTO review_items_new SELECT id, file_id, rel_path, created_seq, created_at, reason, fields, proposal_json, status,
  virtual, version, resolved_at, resolved_by, resolution_json FROM review_items;
DROP TABLE review_items;
ALTER TABLE review_items_new RENAME TO review_items;
CREATE INDEX idx_review_status ON review_items(status, created_at);

-- Files in the trash. The files row of a document points there (status gone, root trash) until the same
-- document arrives again; its file in the trash stays listed here until it is purged.
CREATE TABLE trash (
  rel_path TEXT PRIMARY KEY, file_id TEXT NOT NULL, review_id TEXT, seq INTEGER NOT NULL, at TEXT NOT NULL,
  why TEXT NOT NULL CHECK (why IN ('delete','return')));
CREATE INDEX idx_trash_at ON trash(at);
-- Uploaded originals the ingest agent still has to put into the Mac's Trash.
CREATE TABLE upload_discard (done_path TEXT PRIMARY KEY, file_id TEXT NOT NULL);
