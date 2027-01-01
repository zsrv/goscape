package gamedb

import (
	"errors"
	"net"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestImpatientConn(t *testing.T) {
	const limit = 30 * time.Second
	// pipe returns a connection to a server that says nothing.
	pipe := func(t *testing.T) *impatientConn {
		c, server := net.Pipe()
		t.Cleanup(func() { c.Close(); server.Close() })
		return &impatientConn{Conn: c, limit: limit}
	}
	read := func(c net.Conn) (time.Duration, error) {
		start := time.Now()
		_, err := c.Read(make([]byte, 1))
		return time.Since(start), err
	}

	t.Run("nobody waits for ever", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := pipe(t)
			for range 2 {
				if took, err := read(c); !errors.Is(err, os.ErrDeadlineExceeded) || took != limit {
					t.Errorf("read gave up after %v with %v, want %v", took, err, limit)
				}
			}
			start := time.Now()
			if _, err := c.Write([]byte("?")); !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(start) != limit {
				t.Errorf("write gave up after %v with %v, want %v", time.Since(start), err, limit)
			}
		})
	})
	t.Run("a deadline of pgx's counts", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := pipe(t)
			// pgx has the context of a query end during the read, and before
			// the next one.
			time.AfterFunc(time.Second, func() { c.SetDeadline(time.Now()) })
			if took, err := read(c); !errors.Is(err, os.ErrDeadlineExceeded) || took != time.Second {
				t.Errorf("read ended after %v with %v, want 1s", took, err)
			}
			if took, err := read(c); !errors.Is(err, os.ErrDeadlineExceeded) || took != 0 {
				t.Errorf("read after the deadline ended after %v with %v, want at once", took, err)
			}
			c.SetDeadline(time.Time{})
			if took, err := read(c); !errors.Is(err, os.ErrDeadlineExceeded) || took != limit {
				t.Errorf("read gave up after %v with %v, want %v", took, err, limit)
			}
		})
	})
}

func TestLimitWaiting(t *testing.T) {
	parse := func(dsn string) *pgx.ConnConfig {
		conf, err := pgx.ParseConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		return conf
	}
	conf := parse("postgres://u@h/db")
	limitWaiting(conf, 30*time.Second)
	if got := conf.RuntimeParams["statement_timeout"]; got != "30000" || conf.ConnectTimeout != connectTimeout {
		t.Errorf("statement_timeout %q, connect timeout %v", got, conf.ConnectTimeout)
	}
	conf = parse("postgres://u@h/db?statement_timeout=5000&connect_timeout=3")
	limitWaiting(conf, 30*time.Second)
	if got := conf.RuntimeParams["statement_timeout"]; got != "5000" || conf.ConnectTimeout != 3*time.Second {
		t.Errorf("the DSN's own: statement_timeout %q, connect timeout %v; want them kept", got, conf.ConnectTimeout)
	}
	conf = parse("postgres://u@h/db")
	limitWaiting(conf, 0)
	if got, set := conf.RuntimeParams["statement_timeout"]; set {
		t.Errorf("no limit: statement_timeout %q, want none", got)
	}
}
