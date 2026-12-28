package developer

import (
	"context"
	"flag"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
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

// TestSharedLogin runs the real account portal and the real developer portal
// side by side and goes through what a developer does, with nothing but the
// links and forms on the pages. As in modules/website, it is what holds the
// two halves together.
func TestSharedLogin(t *testing.T) {
	db, dbCfg := sqliteDB(t)
	listen := func() net.Listener {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	freePort := func() int {
		l := listen()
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

	lis := listen()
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
	d, err := New(cfg, dbCfg, quiet(), serv)
	if err != nil {
		t.Fatal(err)
	}
	run(NewDeveloperService(d, serv))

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

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	var at *url.URL // the page the browser is on
	open := func(method, to string, form url.Values) string {
		t.Helper()
		if at != nil {
			ref, err := at.Parse(to)
			if err != nil {
				t.Fatal(err)
			}
			to = ref.String()
		}
		req, err := http.NewRequestWithContext(t.Context(), method, to, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Origin", at.Scheme+"://"+at.Host)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		at = resp.Request.URL
		return string(b)
	}
	match := func(body, re string) string {
		t.Helper()
		m := regexp.MustCompile(re).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("at %s: no %s in %s", at, re, body)
		}
		return html.UnescapeString(m[1])
	}
	// submit fills in the form of a page whose address matches action.
	submit := func(body, action string, fields url.Values) string {
		t.Helper()
		m := regexp.MustCompile(`(?s)<form[^>]*action="(` + action + `)".*?</form>`).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("at %s: no form to %s in %s", at, action, body)
		}
		for _, in := range regexp.MustCompile(`<input type="hidden" name="([^"]*)" value="([^"]*)">`).FindAllStringSubmatch(m[0], -1) {
			fields.Set(in[1], html.UnescapeString(in[2]))
		}
		return open(http.MethodPost, html.UnescapeString(m[1]), fields)
	}
	says := func(body string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(body, w) {
				t.Fatalf("at %s: no %q in %s", at, w, body)
			}
		}
	}

	body := open(http.MethodGet, cfg.PublicURL+"/", nil)
	body = open(http.MethodGet, match(body, `<a href="([^"]*/login\?[^"]*)">Log in</a>`), nil)
	login := url.Values{"email": {"a@example.com"}, "password": {"Sw0rdfish!x"}, "csrf": {match(body, `name="csrf" value="([^"]*)"`)}, "returnTo": {match(body, `name="returnTo" value="([^"]*)"`)}}
	body = open(http.MethodPost, "/login", login)
	if at.String() != cfg.PublicURL+"/" {
		t.Fatalf("after logging in the browser is at %s: %s", at, body)
	}
	says(body, "Before you start", "Two-factor login", "Your account", "Log out")

	// Codes by mail do not do. The page to turn on the app is where it says.
	if err := store.EnableMailStep(t.Context(), id, time.Now()); err != nil {
		t.Fatal(err)
	}
	body = open(http.MethodGet, cfg.PublicURL+"/", nil)
	says(body, "Before you start")
	settings := match(body, `<a href="([^"]*)">Turn it on in your account</a>`)
	if body := open(http.MethodGet, settings, nil); at.String() != settings || !strings.Contains(body, "Two-factor") {
		t.Fatalf("%s leads to %s: %s", settings, at, body)
	}
	if err := store.SetPendingTwoFactor(t.Context(), id, "x"); err != nil {
		t.Fatal(err)
	}
	if err := store.EnableTwoFactor(t.Context(), id, 1, []string{"x"}); err != nil {
		t.Fatal(err)
	}

	body = open(http.MethodGet, cfg.PublicURL+"/", nil)
	body = submit(body, "/teams", url.Values{"name": {"The Archivists"}})
	says(body, "The team is there", "<h1>The Archivists</h1>")
	body = open(http.MethodGet, match(body, `href="(/teams/[^"]*/apps/new)"`), nil)
	body = submit(body, "/teams/[^\"]*/apps", url.Values{"name": {"Rank Bot"}})
	says(body, "The app is registered", "<h1>Rank Bot</h1>")
	body = submit(body, "/apps/[^\"]*/secrets", url.Values{})
	secret := match(body, `<code>(goscape_test_[^<]*)</code>`)
	body = open(http.MethodGet, match(body, `href="(/apps/[^"]*)">I have copied it`), nil)
	says(body, "Secret ending in <code>"+secret[len(secret)-4:]+"</code>")

	body = submit(body, "[^\"]*/logout", url.Values{})
	if at.String() != cfg.PublicURL+"/" || !strings.Contains(body, "Register your software") {
		t.Errorf("after logging out the browser is at %s: %s", at, body)
	}
}
