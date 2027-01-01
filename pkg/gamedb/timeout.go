package gamedb

import (
	"context"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// connectTimeout is how long a connection may take to be made, if the DSN has
// no connect_timeout.
const connectTimeout = 10 * time.Second

// limitWaiting sees to it that nobody waits for PostgreSQL for ever.
//
// The server itself ends a statement that takes too long (statement_timeout).
// That does not help against one that says nothing any more, because it is
// frozen, or because the network between has gone without a word, and the
// callers that have no deadline of their own (pages, housekeeping) would hold
// their connection until the pool is empty. So a connection also gives up when
// it has heard nothing for a little longer than that.
func limitWaiting(conf *pgx.ConnConfig, limit time.Duration) {
	if conf.ConnectTimeout == 0 {
		conf.ConnectTimeout = connectTimeout
	}
	if limit <= 0 {
		return
	}
	if _, set := conf.RuntimeParams["statement_timeout"]; !set {
		conf.RuntimeParams["statement_timeout"] = strconv.FormatInt(limit.Milliseconds(), 10)
	}
	dial := conf.DialFunc
	conf.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &impatientConn{Conn: conn, limit: limit + limit/10}, nil
	}
}

// impatientConn is a connection on which no read and no write waits for longer
// than limit. pgx sets deadlines too, to cut a wait short when a context ends:
// while there is one, it counts.
type impatientConn struct {
	net.Conn
	limit time.Duration

	mu sync.Mutex // so that a deadline of pgx's is not overwritten
	// read and write are the deadlines that pgx has set.
	read, write time.Time
}

func (c *impatientConn) Read(b []byte) (int, error) {
	c.mu.Lock()
	if c.read.IsZero() {
		_ = c.Conn.SetReadDeadline(time.Now().Add(c.limit))
	}
	c.mu.Unlock()
	return c.Conn.Read(b)
}

func (c *impatientConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	if c.write.IsZero() {
		_ = c.Conn.SetWriteDeadline(time.Now().Add(c.limit))
	}
	c.mu.Unlock()
	return c.Conn.Write(b)
}

func (c *impatientConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read, c.write = t, t
	return c.Conn.SetDeadline(t)
}

func (c *impatientConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read = t
	return c.Conn.SetReadDeadline(t)
}

func (c *impatientConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.write = t
	return c.Conn.SetWriteDeadline(t)
}
