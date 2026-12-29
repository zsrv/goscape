package playerdata

import (
	"context"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/dskit/server"
	"github.com/zsrv/goscape/pkg/dskit/services"
	"github.com/zsrv/goscape/pkg/experience"
)

// The module as the app runs it, over a real connection.
func TestPlayerDataService(t *testing.T) {
	db, dbCfg := memoryDB(t)
	w := newWorld(t, db, nil) // for its app and tokens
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
	w.exec(`UPDATE experience_state SET served_at = NULL`)
	p, err := New(cfg, dbCfg, noopLogger(), serv)
	if err != nil {
		t.Fatal(err)
	}
	s := NewPlayerDataService(p, serv)
	if err := services.StartAndAwaitRunning(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	// The login services know now that somebody serves the history.
	if err := experience.Record(t.Context(), db, time.Now(), experience.Report{Source: "x", Batch: 1, Profile: "main", Gains: []experience.Gain{
		{AccountID: 1, Skill: "mining", Hour: experience.Hour(time.Now()), Gained: 10, Total: 10, Level: 1, At: time.Now()}}}); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+lis.Addr().String()+"/v1/player/experience", nil)
	req.Header.Set("Authorization", "Bearer "+w.tokens["Zezima"])
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength < 200 {
		t.Errorf("%s, %d bytes", resp.Status, resp.ContentLength)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := services.StopAndAwaitTerminated(ctx, s); err != nil {
		t.Fatal(err)
	}
	// The one request is counted before the module lets go of the database.
	var n int
	if err := db.QueryRowContext(t.Context(), `SELECT requests FROM developer_usage WHERE client_id = 'production' AND permission = 'experience:read'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d requests noted (%v)", n, err)
	}
}

// The login services stop writing a history that nobody has served for a
// while, so a module that runs for months has to go on saying that it is
// there.
func TestPlayerData_GoesOnSayingThatItServes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db, _ := memoryDB(t)
		p := &PlayerData{log: noopLogger(), db: db, gate: apiaccess.NewGate(db, apiaccess.ExperienceRead, 0, noopLogger())}
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan error)
		go func() { done <- p.running(ctx) }()
		time.Sleep(60 * 24 * time.Hour)
		var at time.Time
		if err := db.QueryRowContext(t.Context(), `SELECT served_at FROM experience_state`).Scan(&at); err != nil || time.Since(at) > saysServingEvery {
			t.Errorf("after two months the history was last seen served %v ago (%v)", time.Since(at), err)
		}
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func TestNew_RejectsInvalidConfig(t *testing.T) {
	_, dbCfg := memoryDB(t)
	for name, edit := range map[string]func(*Config){
		"a negative limit": func(c *Config) { c.BackstopRate = -1 },
		"no profile":       func(c *Config) { c.Profile = "" },
	} {
		cfg := defaultConfig()
		edit(&cfg)
		if _, err := New(cfg, dbCfg, noopLogger(), nil); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
