package developer

import (
	"bufio"
	"context"
	"encoding/json"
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
	"github.com/zsrv/goscape/modules/feed"
	"github.com/zsrv/goscape/modules/hiscore"
	"github.com/zsrv/goscape/modules/playerdata"
	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/dskit/server"
	"github.com/zsrv/goscape/pkg/dskit/services"
	"github.com/zsrv/goscape/pkg/util/testport"
)

// TestSharedLogin runs the real account portal, developer portal and APIs side
// by side and goes through what a developer does, with nothing but
// the links, forms and addresses on the pages. As in modules/website, it is
// what holds the halves together.
func TestSharedLogin(t *testing.T) {
	db, dbCfg := sqliteDB(t)
	listen := func() net.Listener {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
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
	acctCfg.HTTPListenPort, acctCfg.GRPCListenPort = testport.Free(t), testport.Free(t)
	acctCfg.PublicURL = "http://127.0.0.1:" + strconv.Itoa(acctCfg.HTTPListenPort)
	acctCfg.Argon2 = account.Argon2Config{MemoryKiB: 8 * 1024, Time: 1, Parallelism: 1, MaxConcurrent: 4}
	acctCfg.Website.Origins = []string{cfg.PublicURL}
	portal, err := account.New(acctCfg, dbCfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	run(portal)

	apiLis := listen()
	var apiCfg hiscore.Config
	apiCfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	apiCfg.Enable = true
	apiCfg.Revision = 291
	apiCfg.Server.Listener, apiCfg.Server.Log = apiLis, quiet()
	server.DisableSignalHandling(&apiCfg.Server)
	apiServ, err := server.New(apiCfg.Server)
	if err != nil {
		t.Fatal(err)
	}
	hs, err := hiscore.New(apiCfg, dbCfg, quiet(), apiServ)
	if err != nil {
		t.Fatal(err)
	}
	api := hiscore.NewHiscoreService(hs, apiServ)
	run(api)

	feedLis := listen()
	var feedCfg feed.Config
	feedCfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	feedCfg.Enable = true
	feedCfg.Revision = 291
	feedCfg.Server.Listener, feedCfg.Server.Log = feedLis, quiet()
	server.DisableSignalHandling(&feedCfg.Server)
	feedServ, err := server.New(feedCfg.Server)
	if err != nil {
		t.Fatal(err)
	}
	f, err := feed.New(feedCfg, dbCfg, quiet(), feedServ)
	if err != nil {
		t.Fatal(err)
	}
	run(feed.NewFeedService(f, feedServ))

	playerLis := listen()
	var playerCfg playerdata.Config
	playerCfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	playerCfg.Enable = true
	playerCfg.Revision = 291
	playerCfg.Server.Listener, playerCfg.Server.Log = playerLis, quiet()
	server.DisableSignalHandling(&playerCfg.Server)
	playerServ, err := server.New(playerCfg.Server)
	if err != nil {
		t.Fatal(err)
	}
	pd, err := playerdata.New(playerCfg, dbCfg, quiet(), playerServ)
	if err != nil {
		t.Fatal(err)
	}
	run(playerdata.NewPlayerDataService(pd, playerServ))

	cfg.APIs.PlayerData.URL = "http://" + playerLis.Addr().String()
	cfg.APIs.Hiscores.URL = "http://" + apiLis.Addr().String()
	cfg.APIs.Feed.URL, cfg.APIs.Feed.Approval = "http://"+feedLis.Addr().String(), approvalAutomatic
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

	// What the pages say about using the API is true: the address the token
	// is from, and those the API is at.
	exchange := func(client, secret string, form url.Values) (access, refresh string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, match(body, `(http://[^ <]*/oidc/token)`), strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth(client, secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var tok struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			Error        string `json:"error_description"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil || tok.AccessToken == "" {
			t.Fatalf("no token: %d %v %s", resp.StatusCode, err, tok.Error)
		}
		return tok.AccessToken, tok.RefreshToken
	}
	token := func(client, secret string) string {
		t.Helper()
		access, _ := exchange(client, secret, url.Values{"grant_type": {"client_credentials"}})
		return access
	}
	ask := func(address, token string, status int) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.Header.Get("Content-Type") == "text/event-stream" { // it does not end
			if line, _ := bufio.NewReader(resp.Body).ReadString(':'); line != "retry:" {
				t.Errorf("GET %s: a stream that begins with %q", address, line)
			}
			return
		}
		if b, _ := io.ReadAll(resp.Body); resp.StatusCode != status {
			t.Errorf("GET %s: %d, want %d: %s", address, resp.StatusCode, status, b)
		}
	}
	appPage := at.String()
	testClient := match(body, `<code>(goscape-test-[^<]*)</code>`)
	body = submit(body, "/apps/[^\"]*/access", url.Values{})
	says(body, "Your app has access")
	liveClient := match(body, `<code>(goscape-production-[^<]*)</code>`)
	live := match(open(http.MethodPost, at.Path+"/secrets", url.Values{"environment": {"production"}, "csrf": {match(body, `name="csrf" value="([^"]*)"`)}}), `<code>(goscape_production_[^<]*)</code>`)
	body = open(http.MethodGet, "/apis/hiscores", nil)
	try := match(body, `(http://[^ <]*/test/v1/players/[^ <]*)`)
	ask(try, token(testClient, secret), http.StatusOK)
	ask(cfg.APIs.Hiscores.URL+"/v1/skills", token(liveClient, live), http.StatusOK)
	ask(try, token(liveClient, live), http.StatusForbidden)

	// The other API, whose tokens were no good before the app had access.
	body = open(http.MethodGet, "/apis/feed", nil)
	try, stream := match(body, `"(http://[^ "<]*/test/v1/events\?[^ "<]*)"`), match(body, `"(http://[^ "<]*/test/v1/events/stream)"`)
	both := token(testClient, secret)
	ask(try, both, http.StatusOK)
	ask(stream, both, http.StatusOK)
	ask(cfg.APIs.Feed.URL+"/v1/events", token(liveClient, live), http.StatusForbidden)
	_, body, _ = strings.Cut(open(http.MethodGet, appPage, nil), ">Event feed</a>")
	says(submit(body, "/apps/[^\"]*/access", url.Values{}), "Your app has access")
	body = open(http.MethodGet, "/apis/feed", nil)
	ask(cfg.APIs.Feed.URL+"/v1/events/stream", token(liveClient, live), http.StatusOK)

	// The one that takes a player's consent, as its page has it: the address
	// that asks them, the characters there are to pick from, and the code that
	// comes back.
	body = open(http.MethodGet, appPage, nil)
	body = submit(body, "/apps/[^\"]*/addresses", url.Values{"address": {match(body, `<code>(http://localhost:[^<]*)</code> will do`)}})
	says(body, "Players can come back to the address now")
	page := open(http.MethodGet, "/apis/playerdata", nil)
	const verifier = "a-verifier-that-nobody-but-this-visit-knows-0123456789"
	authorize := strings.NewReplacer("\\\n", "", "$CLIENT_ID", testClient, "$CHALLENGE", apiaccess.Challenge(verifier)).Replace(match(page, `(?s)echo "(http[^"]*)"`))
	body = open(http.MethodGet, authorize, nil)
	says(body, "Rank Bot asks to see one of your characters", "This is a trial run")
	body = submit(body, "/oidc/authorize/character", url.Values{"character": {apiaccess.MadeUpPlayers[1].ID}, "answer": {"yes"}})
	back, err := url.Parse(match(body, `<a[^>]* href="(http://localhost:3000/callback\?[^"]*)"`))
	if err != nil || back.Query().Get("state") != "try" {
		t.Fatalf("the browser is sent to %v (%v)", back, err)
	}
	body = page
	access, refresh := exchange(testClient, secret, url.Values{"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")},
		"redirect_uri": {match(page, `-d redirect_uri=([^ ]*) `)}, "code_verifier": {verifier}})
	try = match(page, `"(http://[^ "<]*/test/v1/player/experience\?[^ "<]*)"`)
	ask(try, access, http.StatusOK)
	ask(try, token(testClient, secret), http.StatusForbidden)
	ask(cfg.APIs.PlayerData.URL+"/v1/player", access, http.StatusForbidden)
	access, _ = exchange(testClient, secret, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
	ask(try, access, http.StatusOK)

	at = nil
	says(open(http.MethodGet, appPage, nil), "Last used")
	// The API writes down what it counted before it stops.
	if err := services.StopAndAwaitTerminated(t.Context(), api); err != nil {
		t.Fatal(err)
	}
	if row := regexp.MustCompile(`(?s)<tr><td>2\d{3}-[\d-]*</td><td>Hiscores</td>.*?</tr>`).FindString(open(http.MethodGet, strings.Split(appPage, "?")[0]+"/usage", nil)); strings.Count(row, ">1</td>") != 2 {
		t.Errorf("usage, want one request in each environment: %s", row)
	}

	body = submit(open(http.MethodGet, appPage, nil), "[^\"]*/logout", url.Values{})
	if at.String() != cfg.PublicURL+"/" || !strings.Contains(body, "Register your software") {
		t.Errorf("after logging out the browser is at %s: %s", at, body)
	}
}
