package feed

import (
	"bufio"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/dskit/server"
	"github.com/zsrv/goscape/pkg/dskit/services"
	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/webhook"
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

// Webhooks as the app runs them. The server that they lead to is on this
// machine, which has to be allowed, and has a certificate that nobody trusts,
// which is as far as it gets.
func TestFeedService_Webhooks(t *testing.T) {
	other := httptest.NewUnstartedServer(http.NotFoundHandler())
	other.Config.ErrorLog = log.New(io.Discard, "", 0)
	other.StartTLS()
	defer other.Close()
	for name, tt := range map[string]struct {
		cfg  WebhooksConfig
		want string
	}{
		"off":         {WebhooksConfig{AllowNetworks: []string{"127.0.0.0/8"}}, "checking"},
		"not allowed": {WebhooksConfig{Enable: true}, "off Its name does not lead to an address on the public internet."},
		"allowed":     {WebhooksConfig{Enable: true, AllowNetworks: []string{"127.0.0.0/8"}}, "off Its certificate is not one that is trusted for this name."},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := memoryDB(t)
			w := newWorld(t, db, nil)
			now := time.Now().UTC()
			w.exec(`INSERT INTO developer_webhook (public_id, client_id, url, types, secret, state, off_why, due_at, created_at) VALUES ('w', 'test', ?, '', ?, 'checking', 'new', ?, ?)`,
				other.URL, webhook.NewSecret(), now, now)
			cfg := defaultConfig()
			cfg.Webhooks = tt.cfg
			f := &Feed{cfg: cfg, log: noopLogger(), db: db, serv: &server.Server{HTTP: http.NewServeMux(), HTTPServer: &http.Server{}}}
			if err := f.prepare(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithCancel(t.Context())
			done := make(chan error)
			go func() { done <- f.running(ctx) }()
			var got string
			for range 60 {
				if err := db.QueryRowContext(t.Context(), `SELECT TRIM(state || ' ' || problem) FROM developer_webhook`).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got == tt.want && name != "off" {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if got != tt.want {
				t.Errorf("%q, want %q", got, tt.want)
			}
			// The developer portal goes by this.
			if on, err := events.Sends(t.Context(), db, time.Now()); err != nil || on != tt.cfg.Enable {
				t.Errorf("known to send: %t (%v)", on, err)
			}
			stop()
			if err := <-done; err != nil {
				t.Error(err)
			}
		})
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
