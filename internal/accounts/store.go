package accounts

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/pressly/goose/v3"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store is the database. It is safe for concurrent use, also by several
// processes.
type Store struct {
	// OnWrite, unless nil, is told how each attempt to change the database ended,
	// with nil for a success. Set it before anything else uses the Store.
	OnWrite func(error)

	db  *sql.DB
	now func() time.Time
}

// Open opens the database at path, or creates it, and brings it up to date.
func Open(ctx context.Context, path string, now func() time.Time) (*Store, error) {
	s, err := open(ctx, path, now)
	if err != nil {
		return nil, fmt.Errorf("accounts in %s: %w", path, err)
	}
	return s, nil
}

func open(ctx context.Context, path string, now func() time.Time) (*Store, error) {
	// SQLite would let others on this computer read a file that it makes.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	// The file can be older than this, such as a backup that was put back.
	if err := errors.Join(f.Chmod(0o600), f.Close()); err != nil {
		return nil, err
	}
	full, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// Transactions lock at their start, since one that first reads cannot wait
	// for its turn to write.
	address := url.URL{Scheme: "file", Path: filepath.ToSlash(full), RawQuery: url.Values{
		"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(1)"},
		"_txlock": {"immediate"},
	}.Encode()}
	db, err := sql.Open("sqlite", address.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(ctx, db); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &Store{db: db, now: now}, nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, files)
	if err != nil {
		return err
	}
	// Another process that opens the database at the same moment gets in the way
	// of a migration, and has then made it.
	for wait := 50 * time.Millisecond; ; wait *= 2 {
		if _, err = p.Up(ctx); err == nil || wait > time.Second {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}

// Ping reports whether sessions can be read, which every request needs.
func (s *Store) Ping(ctx context.Context) error {
	var found bool
	return s.db.QueryRowContext(ctx, `SELECT EXISTS (`+selectSessions+`)`).Scan(&found)
}

// Backup writes a copy of the database to a new file at path, as it is at one
// moment.
func (s *Store) Backup(ctx context.Context, path string) error {
	// SQLite takes an empty file, but would let others read one that it makes.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Invite makes an account called name, and a link to it.
func (s *Store) Invite(ctx context.Context, name string) (token string, err error) {
	if err := checkName(name); err != nil {
		return "", err
	}
	err = s.atomically(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO accounts (name, created) VALUES (?, ?)`, name, s.now().Unix())
		var failed *sqlite.Error
		if errors.As(err, &failed) && failed.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
			return ErrNameTaken
		}
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		token, err = s.link(ctx, tx, id, InviteLasts)
		return err
	})
	return token, err
}

// NewLink makes another link to an account, which works once.
func (s *Store) NewLink(ctx context.Context, account int64, lasts time.Duration) (token string, err error) {
	err = s.atomically(ctx, func(tx *sql.Tx) error {
		if err := exists(ctx, tx, account); err != nil {
			return err
		}
		token, err = s.link(ctx, tx, account, lasts)
		return err
	})
	return token, err
}

func (s *Store) link(ctx context.Context, tx *sql.Tx, account int64, lasts time.Duration) (string, error) {
	if err := s.removeExpired(ctx, tx); err != nil {
		return "", err
	}
	token := newToken()
	_, err := tx.ExecContext(ctx, `INSERT INTO links (hash, account, expires) VALUES (?, ?, ?)`, hashOf(token), account, s.now().Add(lasts).Unix())
	return token, err
}

func (s *Store) removeExpired(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM links WHERE expires <= ?`, s.now().Unix())
	return err
}

// SignIn uses up a link and starts a session for device.
func (s *Store) SignIn(ctx context.Context, link, device string) (session string, a Account, err error) {
	now := s.now()
	err = s.atomically(ctx, func(tx *sql.Tx) error {
		var account int64
		err := tx.QueryRowContext(ctx, `DELETE FROM links WHERE hash = ? AND expires > ? RETURNING account`, hashOf(link), now.Unix()).Scan(&account)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrBadLink
		}
		if err != nil {
			return err
		}
		if err := s.removeExpired(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE seen <= ?`, oldest(now)); err != nil {
			return err
		}
		session = newToken()
		if _, err := tx.ExecContext(ctx, `INSERT INTO sessions (hash, account, device, created, seen) VALUES (?, ?, ?, ?, ?)`,
			hashOf(session), account, device, now.Unix(), now.Unix()); err != nil {
			return err
		}
		var created int64
		a = Account{ID: account, LastSeen: at(now.Unix())}
		err = tx.QueryRowContext(ctx, `SELECT name, created FROM accounts WHERE id = ?`, account).Scan(&a.Name, &created)
		a.Created = at(created)
		return err
	})
	if err != nil {
		return "", Account{}, err
	}
	return session, a, nil
}

const selectSessions = `SELECT s.id, s.device, s.created, s.seen, a.id, a.name, a.created,
	(SELECT max(seen) FROM sessions WHERE account = a.id)
	FROM sessions s JOIN accounts a ON a.id = s.account `

func scanSession(row interface{ Scan(into ...any) error }) (Session, error) {
	var s Session
	var created, seen, joined, last int64
	err := row.Scan(&s.ID, &s.Device, &created, &seen, &s.Account.ID, &s.Account.Name, &joined, &last)
	s.Created, s.Seen, s.Account.Created, s.Account.LastSeen = at(created), at(seen), at(joined), at(last)
	return s, err
}

// Session finds the session with token, and notes about once a day that it is
// still used. When that cannot be noted, as on a full disk, the session is good
// all the same, and only OnWrite is told.
func (s *Store) Session(ctx context.Context, token string) (Session, error) {
	now := s.now()
	found, err := scanSession(s.db.QueryRowContext(ctx, selectSessions+`WHERE s.hash = ? AND s.seen > ?`, hashOf(token), oldest(now)))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	if err != nil || now.Sub(found.Seen) < renewEvery {
		return found, err
	}
	switch err := s.one(ctx, ErrNoSession, `UPDATE sessions SET seen = ? WHERE id = ?`, now.Unix(), found.ID); {
	case errors.Is(err, ErrNoSession):
		return Session{}, err
	case err == nil:
		found.Seen, found.Renewed = at(now.Unix()), true
		found.Account.LastSeen = found.Seen
	}
	return found, nil
}

// Sessions lists the devices that are signed in to an account, the one used
// last first.
func (s *Store) Sessions(ctx context.Context, account int64) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, selectSessions+`WHERE a.id = ? AND s.seen > ? ORDER BY s.seen DESC, s.id DESC`, account, oldest(s.now()))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Session
	for rows.Next() {
		found, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, found)
	}
	return out, rows.Err()
}

// EndSession signs out one device of an account and cancels the account's
// unused links, since a lost device may have made one.
func (s *Store) EndSession(ctx context.Context, account, session int64) error {
	return s.atomically(ctx, func(tx *sql.Tx) error {
		ended, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ? AND account = ?`, session, account)
		if err != nil {
			return err
		}
		if n, err := ended.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return ErrNoSession
		}
		return cancelLinks(ctx, tx, account)
	})
}

// EndOthers signs out every device of an account but the one of the session
// keep, and cancels the account's unused links.
func (s *Store) EndOthers(ctx context.Context, account, keep int64) error {
	return s.atomically(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE account = ? AND id <> ?`, account, keep); err != nil {
			return err
		}
		return cancelLinks(ctx, tx, account)
	})
}

func cancelLinks(ctx context.Context, tx *sql.Tx, account int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM links WHERE account = ?`, account)
	return err
}

// SignOut ends every session of an account and cancels its unused links.
func (s *Store) SignOut(ctx context.Context, account int64) error {
	return s.atomically(ctx, func(tx *sql.Tx) error {
		if err := exists(ctx, tx, account); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE account = ?`, account); err != nil {
			return err
		}
		return cancelLinks(ctx, tx, account)
	})
}

// Document is an account's boards as text, which is empty for a new one.
func (s *Store) Document(ctx context.Context, account int64) (string, error) {
	var text string
	err := s.db.QueryRowContext(ctx, `SELECT document FROM accounts WHERE id = ?`, account).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoAccount
	}
	return text, err
}

// SaveDocument puts text in place of old. If the document is no longer old, it
// is left alone and the error is ErrChanged.
func (s *Store) SaveDocument(ctx context.Context, account int64, old, text string) error {
	return s.atomically(ctx, func(tx *sql.Tx) error {
		if err := exists(ctx, tx, account); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE accounts SET document = ? WHERE id = ? AND document = ?`, text, account, old)
		return changed(res, err, ErrChanged)
	})
}

// Accounts lists every account by name.
func (s *Store) Accounts(ctx context.Context) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.name, a.created, max(s.seen)
		FROM accounts a LEFT JOIN sessions s ON s.account = a.id AND s.seen > ? GROUP BY a.id ORDER BY a.name`, oldest(s.now()))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Account
	for rows.Next() {
		var a Account
		var created int64
		var seen sql.NullInt64
		if err := rows.Scan(&a.ID, &a.Name, &created, &seen); err != nil {
			return nil, err
		}
		a.Created = at(created)
		if seen.Valid {
			a.LastSeen = at(seen.Int64)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Find returns the ID of the account called name, and the name as it was given.
// Letter case does not matter, as it does not for a new account.
func (s *Store) Find(ctx context.Context, name string) (id int64, given string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id, name FROM accounts WHERE name = ?`, name).Scan(&id, &given)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNoAccount
	}
	return id, given, err
}

// Delete removes an account with its boards, links and sessions.
func (s *Store) Delete(ctx context.Context, account int64) error {
	return s.one(ctx, ErrNoAccount, `DELETE FROM accounts WHERE id = ?`, account)
}

// atomically does all of do or nothing.
func (s *Store) atomically(ctx context.Context, do func(*sql.Tx) error) error {
	return s.told(ctx, func() error {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := do(tx); err != nil {
			_ = tx.Rollback()
			return err
		}
		return tx.Commit()
	}())
}

// one runs a statement that changes one row, or gives none.
func (s *Store) one(ctx context.Context, none error, query string, args ...any) error {
	res, err := s.db.ExecContext(ctx, query, args...)
	return s.told(ctx, changed(res, err, none))
}

// refusals are errors that say nothing about whether the database can be
// changed.
var refusals = []error{ErrNameTaken, ErrNoAccount, ErrBadLink, ErrNoSession, ErrChanged}

// told passes err, the end of a change, to OnWrite and returns it.
func (s *Store) told(ctx context.Context, err error) error {
	left := errors.Is(ctx.Err(), context.Canceled)
	if s.OnWrite != nil && !left && !slices.ContainsFunc(refusals, func(r error) bool { return errors.Is(err, r) }) {
		s.OnWrite(err)
	}
	return err
}

func changed(res sql.Result, err, none error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, none)
	}
	return nil
}

func exists(ctx context.Context, tx *sql.Tx, account int64) error {
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM accounts WHERE id = ?`, account).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoAccount
	}
	return err
}

func at(unix int64) time.Time { return time.Unix(unix, 0).UTC() }

// oldest is when a session was last used that ends at now.
func oldest(now time.Time) int64 { return now.Add(-SessionLasts).Unix() }
