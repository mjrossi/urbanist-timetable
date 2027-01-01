-- +goose Up
CREATE TABLE accounts (
  -- AUTOINCREMENT, so that the ID of a deleted account is never another's.
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL UNIQUE COLLATE NOCASE,
  created INTEGER NOT NULL,
  document TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE links (
  hash BLOB PRIMARY KEY,
  account INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  expires INTEGER NOT NULL
) STRICT;
CREATE INDEX links_account ON links(account);

CREATE TABLE sessions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  hash BLOB NOT NULL UNIQUE,
  account INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  device TEXT NOT NULL,
  created INTEGER NOT NULL,
  seen INTEGER NOT NULL
) STRICT;
CREATE INDEX sessions_account ON sessions(account);

-- +goose Down
DROP TABLE sessions;
DROP TABLE links;
DROP TABLE accounts;
