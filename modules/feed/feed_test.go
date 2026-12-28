package feed

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/dskit/server"
	"github.com/zsrv/goscape/pkg/dskit/services"
	events "github.com/zsrv/goscape/pkg/feed"
)

// The module as the app runs it, over a real connection: it starts, serves a
// stream, and stops without waiting for whoever listens.
func TestFeedService(t *testing.T) {
	db, dbCfg := memoryDB(t)
	w := newWorld(t, db, nil) // for its app, tokens and players

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	cfg := defaultConfig()
	cfg.Enable = true
	cfg.Server.Listener, cfg.Server.Log = lis, noopLogger()
	server.DisableSignalHandling(&cfg.Server)
	serv, err := server.New(cfg.Server)
	if err != nil {
		t.Fatal(err)
	}
	w.exec(`UPDATE feed_state SET served_at = NULL`)
	f, err := New(cfg, dbCfg, noopLogger(), serv)
	if err != nil {
		t.Fatal(err)
	}
	s := NewFeedService(f, serv)
	if err := services.StartAndAwaitRunning(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if on, err := events.Served(t.Context(), db, time.Now()); err != nil || !on {
		t.Errorf("the login services are not told that there is a feed (%v)", err)
	}

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+lis.Addr().String()+"/v1/events/stream", nil)
	req.Header.Set("Authorization", "Bearer "+w.tokens[apiaccess.Production])
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s", resp.Status)
	}
	w.up(1, 42)
	lines := bufio.NewReader(resp.Body)
	for {
		line, err := lines.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(line, "data: ") {
			if !strings.Contains(line, `"name":"Zezima"`) || !strings.Contains(line, `"level":42`) {
				t.Error(line)
			}
			break
		}
	}

	begun := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := services.StopAndAwaitTerminated(ctx, s); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(begun); took > 5*time.Second {
		t.Errorf("it took %s to stop", took)
	}
	if _, err := io.Copy(io.Discard, lines); err != nil {
		t.Errorf("the stream did not end as it should: %v", err)
	}
	// The one request is counted before the module lets go of the database.
	var n int
	if err := db.QueryRowContext(t.Context(), `SELECT requests FROM developer_usage WHERE client_id = 'production' AND permission = 'feed:read'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d requests noted (%v)", n, err)
	}
}

// The login services stop writing events for a feed that has not been heard of
// for a while, so a module that runs for months has to go on saying that it is
// there.
func TestFeed_GoesOnSayingThatItServes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db, _ := memoryDB(t)
		f := &Feed{log: noopLogger(), db: db, gate: apiaccess.NewGate(db, apiaccess.FeedRead, 0, noopLogger())}
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan error)
		go func() { done <- f.running(ctx) }()
		time.Sleep(60 * 24 * time.Hour)
		if on, err := events.Served(t.Context(), db, time.Now()); err != nil || !on {
			t.Errorf("after two months the feed is not known to be served (%v)", err)
		}
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func TestNew_RejectsInvalidConfig(t *testing.T) {
	cfg := defaultConfig()
	cfg.StreamsPerApp = -1
	_, dbCfg := memoryDB(t)
	if _, err := New(cfg, dbCfg, noopLogger(), nil); err == nil {
		t.Error("no error")
	}
}
