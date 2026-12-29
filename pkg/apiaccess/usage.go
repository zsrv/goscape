package apiaccess

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// writeEvery is how often a gate writes down what it has counted.
const writeEvery = 15 * time.Second

type usageKey struct {
	clientID string
	day      string // UTC, as 2026-12-28
}

type usage struct{ requests, refused int64 }

// Run writes what the gate counts to developer_usage every so often, and what
// is left when ctx ends. Stop letting requests in before that.
func (g *Gate) Run(ctx context.Context) {
	if g.Ending(ctx).IsRetired() {
		says := "this version of the API is retired and answers nothing"
		if len(g.version.Beside()) == 0 {
			says += "; its module can be switched off"
		}
		g.log.Info(says, slog.String("version", g.version.String()))
	}
	tick := time.Tick(writeEvery)
	for {
		select {
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			g.write(last)
			return
		case <-tick:
			g.write(ctx)
		}
	}
}

// write adds the counts to the database. What cannot be written is kept for
// the next time.
func (g *Gate) write(ctx context.Context) {
	g.mu.Lock()
	counted := g.usage
	g.usage = map[usageKey]usage{}
	g.forget(g.now())
	g.mu.Unlock()

	var failed error
	for key, u := range counted {
		if failed == nil {
			if failed = g.writeOne(ctx, key, u); failed == nil {
				continue
			}
		}
		g.mu.Lock()
		now := g.usage[key]
		g.usage[key] = usage{now.requests + u.requests, now.refused + u.refused}
		g.mu.Unlock()
	}
	if failed != nil {
		g.log.Warn("usage of the APIs not written down, trying again later", slog.Any("err", failed))
	}
}

func (g *Gate) writeOne(ctx context.Context, key usageKey, u usage) error {
	// Nothing is written for an app that was deleted meanwhile. Several
	// processes may add to one row.
	_, err := g.db.ExecContext(ctx, g.db.Rebind(`INSERT INTO developer_usage (client_id, permission, version, day, requests, refused)
		SELECT client_id, CAST(? AS TEXT), CAST(? AS INTEGER), CAST(? AS TEXT), CAST(? AS BIGINT), CAST(? AS BIGINT) FROM developer_client WHERE client_id = ?
		ON CONFLICT (client_id, permission, version, day) DO UPDATE SET
			requests = developer_usage.requests + excluded.requests, refused = developer_usage.refused + excluded.refused`),
		g.permission, g.version.Major, key.day, u.requests, u.refused, key.clientID)
	if err != nil {
		return fmt.Errorf("apiaccess: write usage: %w", err)
	}
	return nil
}
