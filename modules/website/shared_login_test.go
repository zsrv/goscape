package website

import (
	"context"
	"flag"
	"html"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/modules/account"
	"github.com/zsrv/goscape/pkg/dskit/server"
	"github.com/zsrv/goscape/pkg/dskit/services"
)

// TestSharedLogin runs the real portal and the real website side by side and
// goes through what a player does: follow "Log in" on the website, log in at
// the portal, be back on the page they left and be known there, and log out
// from it. It is what holds the two modules together: neither imports the
// other, and each one's own tests stand on a copy of the other's half.
func TestSharedLogin(t *testing.T) {
	db, dbCfg := sqliteDB(t)
	freePort := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	run := func(s services.Service) {
		if err := services.StartAndAwaitRunning(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := services.StopAndAwaitTerminated(ctx, s); err != nil {
				t.Error(err)
			}
		})
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t)
	cfg.PublicURL = "http://" + lis.Addr().String()

	var acctCfg account.Config
	acctCfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	acctCfg.Enable = true
	acctCfg.HTTPListenPort, acctCfg.GRPCListenPort = freePort(), freePort()
	acctCfg.PublicURL = "http://127.0.0.1:" + strconv.Itoa(acctCfg.HTTPListenPort)
	acctCfg.Argon2 = account.Argon2Config{MemoryKiB: 8 * 1024, Time: 1, Parallelism: 1}
	acctCfg.Website.Origins = []string{cfg.PublicURL}
	portal, err := account.New(acctCfg, dbCfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	run(portal)

	cfg.Portal.URL = acctCfg.PublicURL
	cfg.Server.Listener, cfg.Server.Log = lis, quiet()
	server.DisableSignalHandling(&cfg.Server)
	serv, err := server.New(cfg.Server)
	if err != nil {
		t.Fatal(err)
	}
	site, err := New(cfg, dbCfg, quiet(), serv)
	if err != nil {
		t.Fatal(err)
	}
	run(NewWebsiteService(site, serv))

	store := account.NewStore(db)
	phc, err := account.HashPassword("Sw0rdfish!x", acctCfg.Argon2)
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.CreateAccount(t.Context(), "a@example.com", phc)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetEmailVerified(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCharacter(t.Context(), id, "some_one", 5); err != nil {
		t.Fatal(err)
	}

	c := browser(t)
	page := cfg.PublicURL + "/hiscores?page=1"
	_, body := get(t, c, page)
	_, body = get(t, c, match(t, body, `<a href="([^"]*/login\?[^"]*)">Log in</a>`))
	form := url.Values{
		"csrf": {match(t, body, `name="csrf" value="([^"]*)"`)}, "return_to": {match(t, body, `name="return_to" value="([^"]*)"`)},
		"email": {"a@example.com"}, "password": {"Sw0rdfish!x"},
	}
	post := func(to string, form url.Values) (*http.Response, string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, to, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return do(t, c, req)
	}
	resp, body := post(cfg.Portal.URL+"/login", form)
	if got := resp.Request.URL.String(); got != page {
		t.Fatalf("after logging in the browser is at %s, want %s: %s", got, page, body)
	}
	if !strings.Contains(body, ">Your account</a>") {
		t.Errorf("no name has been picked: %s", body)
	}
	chars, err := store.CharactersByAccount(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetDisplayName(t.Context(), id, chars[0].ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, named := get(t, c, page); !strings.Contains(named, ">Some One</a>") {
		t.Errorf("the header does not say the name: %s", named)
	}
	if !strings.Contains(body, "Log out") {
		t.Fatalf("the website does not know who logged in: %s", body)
	}
	if _, front := get(t, c, cfg.PublicURL+"/"); !strings.Contains(front, `<a href="/hiscores/player/some_one">Some One</a>`) {
		t.Errorf("the front page does not list the characters: %s", front)
	}

	resp, body = post(match(t, body, `<form method="post" action="([^"]*)">`), url.Values{
		"csrf": {match(t, body, `name="csrf" value="([^"]*)"`)}, "return_to": {match(t, body, `name="return_to" value="([^"]*)"`)},
	})
	if got := resp.Request.URL.String(); got != page {
		t.Errorf("after logging out the browser is at %s, want %s", got, page)
	}
	if !strings.Contains(body, "Log in") || strings.Contains(body, "Log out") {
		t.Errorf("still logged in after logging out: %s", body)
	}
}

// match is the first group of re in body, as a browser reads it.
func match(t *testing.T, body, re string) string {
	t.Helper()
	m := regexp.MustCompile(re).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no %s in %s", re, body)
	}
	return html.UnescapeString(m[1])
}
