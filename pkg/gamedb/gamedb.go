package gamedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

type dialect int

const (
	dialectSQLite dialect = iota
	dialectPostgres
)

// DB is one service's private connection pool to the central database.
// It embeds *sql.DB so call sites keep the standard query API, and adds
// the dialect-aware Rebind. Services never share a DB value — each
// module Opens its own (independent-clients model, spec §Design 1).
type DB struct {
	*sql.DB
	dialect dialect
}

// Open opens a pool for the configured backend. It does NOT migrate —
// schema lifecycle belongs to the database module (NewMigratorService)
// and to tests via (*DB).Migrate. A nil logger is tolerated (falls back
// to a no-op logger) so library callers outside the module wiring can't
// panic the open path.
func Open(cfg Config, logger *slog.Logger) (*DB, error) {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	switch cfg.Backend {
	case BackendSQLite:
		return openSQLite(cfg.SQLite, logger)
	case BackendPostgres:
		return openPostgres(cfg.Postgres, logger)
	default:
		return nil, fmt.Errorf("gamedb: unknown backend %q", cfg.Backend)
	}
}

func openSQLite(cfg SQLiteConfig, logger *slog.Logger) (*DB, error) {
	if err := ensureDBParentDir(cfg.DSN); err != nil {
		return nil, fmt.Errorf("gamedb: ensure db parent dir: %w", err)
	}
	db, err := sql.Open("sqlite", sqliteDSNWithPragmas(cfg.DSN))
	if err != nil {
		return nil, fmt.Errorf("gamedb: open sqlite: %w", err)
	}
	// One writer at a time is SQLite's own model, and one connection for each
	// service the TS engine's posture (node:sqlite DatabaseSync,
	// src/db/query.ts:13-15). The services do not wait for each other here,
	// though: each has a pool of its own. What keeps their transactions apart
	// is in the DSN, see sqliteDSNWithPragmas.
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		db.Close()
		return nil, fmt.Errorf("gamedb: sqlite pragma journal_mode: %w", err)
	}
	logger.Debug("opened central database", "backend", BackendSQLite, "dsn", cfg.DSN)
	return &DB{DB: db, dialect: dialectSQLite}, nil
}

// openPostgres opens a pooled connection to a Postgres central database.
// OpenDB never dials — connectivity errors (bad host, auth failure,
// missing database) surface on first use (Migrate or the first query),
// which the database module turns into a fail-fast boot error.
func openPostgres(cfg PostgresConfig, logger *slog.Logger) (*DB, error) {
	conf, err := pgx.ParseConfig(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("gamedb: open postgres: %w", err)
	}
	limitWaiting(conf, cfg.QueryTimeout)
	db := stdlib.OpenDB(*conf, stdlib.OptionAfterConnect(timesInUTC))
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	// database/sql keeps two connections by default, and closes the others as
	// soon as nobody uses them: with more than two things going on at once it
	// would open a new one for every few queries.
	db.SetMaxIdleConns(cfg.MaxOpenConns)
	db.SetConnMaxIdleTime(connMaxIdleTime)
	logger.Debug("opened central database", "backend", BackendPostgres)
	return &DB{DB: db, dialect: dialectPostgres}, nil
}

// timesInUTC makes a connection give times out in UTC, as SQLite does. pgx has
// them in the time zone of the machine otherwise, and then a page that shows a
// time, and says that it is UTC, is wrong.
func timesInUTC(_ context.Context, conn *pgx.Conn) error {
	conn.TypeMap().RegisterType(&pgtype.Type{Name: "timestamptz", OID: pgtype.TimestamptzOID, Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC}})
	return nil
}

// connMaxIdleTime is when a connection that nobody has needed is closed.
const connMaxIdleTime = 5 * time.Minute

// sqliteDSNWithPragmas appends what every pooled connection must carry. These
// are per-connection settings (unlike journal_mode, which is persistent in
// the file), so they must ride the DSN — a db.Exec PRAGMA would only
// reach whichever single connection the pool hands out.
//
// synchronous(normal) has a commit not wait for the disk. With a WAL that
// cannot damage the database; a power cut can take back the last commits. The
// players' saves are files of their own and are written through to the disk
// (modules/login). With the default, every login and logout waits for the disk
// in a queue: of a thousand players who come at once most get an error.
//
// _txlock=immediate has a transaction take its turn to write when it begins.
// One that only begins to write after it has read fails at once if another
// service has written in between: busy_timeout has SQLite wait for a lock, but
// no waiting makes what was read true again.
func sqliteDSNWithPragmas(dsn string) string {
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	return dsn + sep + "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(normal)&_txlock=immediate"
}

// ensureDBParentDir creates the parent directory of the sqlite DSN's
// file path (no-op if it already exists or the DSN is in-memory).
// SQLite itself doesn't create missing parent directories — it returns
// SQLITE_CANTOPEN (error 14) on first query.
func ensureDBParentDir(dsn string) error {
	// mode=memory is checked against the full DSN: it lives in the query
	// string, which is stripped below before the path is examined.
	if dsn == ":memory:" || strings.HasPrefix(dsn, "file::memory:") || strings.Contains(dsn, "mode=memory") {
		return nil
	}
	p := strings.TrimPrefix(dsn, "file:")
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	dir := filepath.Dir(p)
	if dir == "" || dir == "." {
		return nil
	}
	return os.MkdirAll(dir, 0o755)
}

// IsForeignKeyViolation reports whether err is an FK-constraint
// violation. Consumers (friends AddFriend/AddIgnore) map it to the TS
// "account missing" drop path: an account deleted between existence
// check and insert must not surface as an internal error (spec §Error
// handling).
func IsForeignKeyViolation(err error) bool {
	if err == nil {
		return false
	}
	// postgres: SQLSTATE 23503 foreign_key_violation.
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code == "23503"
	}
	// modernc.org/sqlite: SQLITE_CONSTRAINT_FOREIGNKEY surfaces as text.
	return strings.Contains(err.Error(), "FOREIGN KEY constraint failed")
}

// IsUniqueViolation reports whether err is a UNIQUE-constraint violation: the
// row that was to be written has a value that another row has.
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	// postgres: SQLSTATE 23505 unique_violation.
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code == "23505"
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// HasTable reports whether the database has a table of this name. The
// revisions' schemas are not all the same, so shared code asks before it
// touches a table that only some of them have. Do not call it while holding a
// transaction: a SQLite pool has one connection, and the transaction has it.
func (d *DB) HasTable(ctx context.Context, name string) (bool, error) {
	q := `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`
	if d.dialect == dialectPostgres {
		q = `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = ?`
	}
	var n int
	if err := d.QueryRowContext(ctx, d.Rebind(q), name).Scan(&n); err != nil {
		return false, fmt.Errorf("gamedb: look for table %s: %w", name, err)
	}
	return n > 0, nil
}

// Rebind converts `?` placeholders to the dialect's form: identity on
// SQLite, $1..$N on Postgres. Call once per statement at the call site.
// Constraint (documented + tested): query strings must not contain '?'
// inside string literals — none of ours do.
func (d *DB) Rebind(query string) string {
	if d.dialect != dialectPostgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	for i := range len(query) {
		if query[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteByte(query[i])
	}
	return b.String()
}
