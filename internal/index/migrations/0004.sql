-- Keys of contracts (§10.8, C264). SQLite cannot change a CHECK, so sender_keys is made anew.
CREATE TABLE sender_keys_new (file_id TEXT NOT NULL, kind TEXT NOT NULL CHECK (kind IN ('qr_iban','iban','account','client','contract')),
  hash TEXT NOT NULL, PRIMARY KEY (file_id, kind));
INSERT INTO sender_keys_new SELECT file_id, kind, hash FROM sender_keys;
DROP TABLE sender_keys;
ALTER TABLE sender_keys_new RENAME TO sender_keys;
CREATE INDEX idx_sender_keys ON sender_keys(kind, hash);
