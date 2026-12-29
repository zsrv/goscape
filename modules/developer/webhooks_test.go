package developer

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/webhook"
)

// due are the webhooks that the feed would send to now.
func (r *realm) due() []apiaccess.Webhook {
	r.t.Helper()
	list, err := apiaccess.Webhooks(r.t.Context(), r.db, r.store.now())
	if err != nil {
		r.t.Fatal(err)
	}
	return list
}

// checked is what the feed does about the one webhook that is being checked.
func (r *realm) checked(problem string) {
	r.t.Helper()
	list := r.due()
	if len(list) != 1 || list[0].State != apiaccess.WebhookChecking {
		r.t.Fatalf("to be checked: %+v", list)
	}
	if err := apiaccess.WebhookChecked(r.t.Context(), r.db, list[0], r.store.now(), 7, problem); err != nil {
		r.t.Fatal(err)
	}
}

// From setting one up to deleting it, with what the feed does in between.
func TestWebhooks(t *testing.T) {
	r := newRealm(t, nil)
	alice := r.enter("alice")
	app := alice.app(alice.team("Team"), "App")
	alice.get(app).has(t, 200, "!Webhooks")
	alice.post(app+"/webhooks", "environment", "test", "address", "https://app.example.com/hook").has(t, 409, "Nothing is sent to webhooks here at the moment")
	r.sendsWebhooks()
	alice.get(app).has(t, 200, `<h2 id="webhooks">Webhooks</h2>`, "Set up a webhook", "Your app needs access to the event feed first", "No webhooks yet")

	a := alice.post(app+"/webhooks", "environment", "test", "address", " https://app.example.com/hook?a=1&b=2 ", "type", "PlayerDeleted", "type", "Nothing", "type", "LevelUp")
	a.has(t, 200, "New webhook of App", "<code>https://app.example.com/hook?a=1&amp;b=2</code>", "<dd>Test</dd>", `href="/apis/feed#webhooks"`)
	page := r.find(a, `href="(/apps/[^"]+/webhooks/[^"]+)">I have copied it`)
	secret := r.find(a, `<code>(whsec_[^<]+)</code>`)
	if n := r.number(`SELECT COUNT(*) FROM developer_webhook WHERE types = 'LevelUp PlayerDeleted' AND secret = ? AND url = ?`, secret, "https://app.example.com/hook?a=1&b=2"); n != 1 {
		t.Error("it is not kept as it was asked for")
	}
	alice.get(page).has(t, 200, "Off.</strong> Turn it on once", "You get what happens from then on", "Turn it on</button>", "!Turn it off", "Nothing yet",
		"<code>LevelUp</code>, <code>PlayerDeleted</code>", "!whsec_", "!Refresh")
	if len(r.due()) != 0 {
		t.Error("it is sent to before it was turned on")
	}

	// The check does not pass the first time.
	alice.did(page + "/on")
	if a := alice.get(page); a.header.Get("Refresh") != "3" {
		t.Errorf("the page does not look again: %v", a.header)
	} else {
		a.has(t, 200, "Checking the address", "Turn it off</button>", "!Turn it on</button>")
	}
	alice.get(app).has(t, 200, "Being checked")
	r.checked("It answered with status 500.")
	a = alice.get(page)
	a.has(t, 200, "did not pass the check.</strong> It answered with status 500.", "Turn it on</button>")
	if a.header.Get("Refresh") != "" {
		t.Error("the page goes on looking")
	}
	alice.get(app).has(t, 200, `<span class="problem">Off</span>`)

	// The next check is made at once if the last one is a while ago, and
	// otherwise not.
	r.pass(10 * time.Minute)
	alice.did(page + "/on")
	alice.get(page).has(t, 200, "Checking the address")
	r.checked("It answered with status 500.")
	alice.did(page + "/on")
	alice.did(page + "/on")
	if len(r.due()) != 0 {
		t.Error("checked again right away")
	}
	alice.get(page).has(t, 200, "Checking the address", "!status 500")
	r.pass(apiaccess.CheckAgainAfter)
	r.checked("")
	alice.get(page).has(t, 200, "<strong>On</strong> since", "28 December 2026, 09:40 UTC", "turned off by itself after a day", "!Turn it on</button>")
	alice.get(app).has(t, 200, "<span>On</span>")

	w := r.due()[0]
	if err := apiaccess.WebhookDelivered(t.Context(), r.db, w, r.store.now(), 8); err != nil {
		t.Fatal(err)
	}
	alice.get(page).has(t, 200, "1 delivery, the last")
	r.pass(time.Minute)
	w = r.due()[0]
	if err := apiaccess.WebhookFailed(t.Context(), r.db, w, r.store.now(), 8, 9, "It <b>did</b> not answer in time.", r.store.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	alice.get(page).has(t, 200, "Deliveries have failed since", "09:41 UTC", "It &lt;b&gt;did&lt;/b&gt; not", "The next attempt is due", "10:41 UTC", "fail for 3 days")
	alice.get(app).has(t, 200, "Failing")

	alice.did(page + "/off")
	alice.did(page + "/off")
	alice.get(app).has(t, 200, "<span>Off</span>")
	alice.get(page+"?done=webhook-off").has(t, 200, "Somebody in your team turned it off", "goes on where it stopped", "The webhook is off", "!It &lt;b")
	for why, want := range map[apiaccess.WebhookOffWhy]string{
		apiaccess.OffFailing: "because deliveries failed for 3 days", apiaccess.OffGone: "status 410", apiaccess.OffDay: "its day is over",
	} {
		r.exec(`UPDATE developer_webhook SET off_why = ?`, string(why))
		alice.get(page).has(t, 200, want, "Turn it on</button>")
	}

	alice.did(page + "/delete")
	alice.get(page).has(t, 404)
	alice.get(app+"?done=webhook-deleted").has(t, 200, "Nothing more is sent to its address", "!app.example.com/hook")
	for action, want := range map[string]int{"webhook_create": 1, "webhook_on": 3, "webhook_off": 1, "webhook_delete": 1} {
		if n := r.number(`SELECT COUNT(*) FROM portal_audit_log WHERE action = ?`, "developer."+action); n != want {
			t.Errorf("%s is on record %d times, want %d", action, n, want)
		}
	}
	if n := r.number(`SELECT COUNT(*) FROM portal_audit_log WHERE details LIKE '%whsec_%'`); n != 0 {
		t.Error("a secret is on record")
	}
}

// With no types ticked there are all, also those there will be.
func TestWebhooks_AllTypes(t *testing.T) {
	r := newRealm(t, nil)
	r.sendsWebhooks()
	alice := r.enter("alice")
	page := alice.hook(alice.app(alice.team("Team"), "App"), "test", "https://app.example.com/hook")
	alice.get(page).has(t, 200, "All, also those of types that are added later")
	alice.did(page + "/on")
	if w := r.due(); len(w) != 1 || len(w[0].Types) != 0 {
		t.Errorf("%+v", w)
	}
}

func TestWebhooks_Secret(t *testing.T) {
	r := newRealm(t, nil)
	r.sendsWebhooks()
	alice := r.enter("alice")
	app := alice.app(alice.team("Team"), "App")
	a := alice.post(app+"/webhooks", "environment", "test", "address", "https://app.example.com/hook")
	secrets := []string{r.find(a, `<code>(whsec_[^<]+)</code>`)}
	page := r.find(a, `href="(/apps/[^"]+/webhooks/[^"]+)">I have copied it`)
	alice.did(page + "/on")
	r.checked("")
	signs := func(want ...string) {
		t.Helper()
		if w := r.due(); len(w) != 1 || fmt.Sprint(w[0].Secrets) != fmt.Sprint(want) {
			t.Errorf("signed with %q, want %q", w[0].Secrets, want)
		}
	}
	signs(secrets[0])
	for range 2 {
		alice.get(page).has(t, 200, "!whsec_")
		a := alice.post(page + "/secret")
		a.has(t, 200, "New secret for the webhook of App", "within 24 hours", "<code>https://app.example.com/hook</code>")
		secrets = append(secrets, r.find(a, `<code>(whsec_[^<]+)</code>`))
		signs(secrets[len(secrets)-1], secrets[len(secrets)-2])
		alice.get(page).has(t, 200, "The one before is good until", "29 December 2026, 09:30 UTC", "stops being good at once")
	}
	r.pass(24 * time.Hour)
	signs(secrets[2])
	alice.get(page).has(t, 200, "!The one before is good until", "!stops being good at once")
	if n := r.number(`SELECT COUNT(*) FROM portal_audit_log WHERE action = 'developer.webhook_secret'`); n != 2 {
		t.Errorf("%d changes on record", n)
	}
	for _, s := range secrets {
		if _, err := webhook.Sign([]string{s}, "x", time.Now(), nil); err != nil {
			t.Error(err)
		}
	}
}

// In production it takes access to the feed, and an app that is not paused.
func TestWebhooks_Access(t *testing.T) {
	r := newRealm(t, nil)
	r.sendsWebhooks()
	alice, root := r.enter("alice"), r.enter("root")
	r.makeAdmin(root)
	app := alice.app(alice.team("Team"), "App")
	page := alice.hook(app, "production", "https://app.example.com/hook")
	alice.get(page).has(t, 200, "once your app has access to the event feed", "!Turn it on</button>")
	alice.post(page+"/on").has(t, 409, "no access to the event feed in production")

	alice.did(app+"/access", "api", "feed", "purpose", "A bot")
	root.did("/admin/requests/"+r.requestOf(app), "decision", "approved", "per_minute", "60")
	alice.get(app).has(t, 200, "!needs access to the event feed first")
	root.did("/admin"+app+"/pause", "reason", "Too much")
	alice.get(page).has(t, 200, "cannot be turned on while your app is paused", "!Turn it on</button>")
	alice.post(page+"/on").has(t, 409, "Your app is paused")
	root.did("/admin" + app + "/resume")
	alice.did(page + "/on")
	root.did("/admin"+app+"/pause", "reason", "Too much")
	r.pass(2 * time.Minute)
	alice.get(page).has(t, 200, "Not checked yet", "Nothing is sent while your app is paused")
	root.did("/admin" + app + "/resume")
	r.checked("")
	alice.get(page).has(t, 200, "<strong>On</strong>", "!turned off by itself", "!Nothing is sent")
	root.did("/admin"+app+"/pause", "reason", "Too much")
	alice.get(page).has(t, 200, "<strong>On</strong>", "Nothing is sent while your app is paused")
	root.get("/admin"+app).has(t, 200, "<dt>Webhooks</dt><dd>https://app.example.com/hook (production, on, 0 delivered)</dd>")
	root.did("/admin" + app + "/resume")
	r.exec(`DELETE FROM developer_grant`)
	alice.get(page).has(t, 200, "no access to the event feed any more")

	// Nobody sends any more. What is there can still be looked after.
	r.pass(2 * time.Hour)
	alice.get(page).has(t, 200, "Nothing is sent to webhooks here at the moment", "Turn it off</button>")
	alice.get(app).has(t, 200, "Nothing is sent to webhooks here at the moment", "https://app.example.com/hook</a>", "!Set up a webhook")
	alice.did(page + "/off")
	alice.get(page).has(t, 200, "cannot be turned on", "!Turn it on</button>")
}

func TestWebhooks_Form(t *testing.T) {
	r := newRealm(t, nil)
	r.sendsWebhooks()
	alice, eve := r.enter("alice"), r.enter("eve")
	app, theirs := alice.app(alice.team("Team"), "App"), eve.app(eve.team("Other"), "Theirs")
	alice.post(app+"/webhooks", "environment", "test", "address", "http://app.example.com/<b>", "type", "LevelUp").
		has(t, 422, "It must begin with https://.", `value="http://app.example.com/&lt;b&gt;"`, `id="webhook-test-problem"`, "!webhook-production-problem", `value="LevelUp" checked`, `value="PlayerDeleted">`)
	alice.post(app+"/webhooks", "environment", "staging", "address", "https://app.example.com/").has(t, 404)

	page := alice.hook(app, "test", "https://app.example.com/1")
	alice.post(app+"/webhooks", "environment", "test", "address", "https://app.example.com/1").has(t, 409, "a webhook for this address already")
	together(6, func(i int) {
		if a := alice.post(app+"/webhooks", "environment", "test", "address", "https://app.example.com/"+strings.Repeat("x", i+1)); a.status != 200 && a.status != 409 {
			t.Errorf("%d: %s", a.status, a.body)
		}
	})
	if n := r.number(`SELECT COUNT(*) FROM developer_webhook`); n != webhooksPerClient {
		t.Errorf("%d webhooks", n)
	}
	alice.get(app).has(t, 200, "as many as there can be", "Your app needs access")
	alice.post(app+"/webhooks", "environment", "test", "address", "https://app.example.com/more").has(t, 409, "There are 3 webhooks already")
	alice.hook(app, "production", "https://app.example.com/1") // counts for itself

	// By the address of one's own app, another's webhook is not there.
	other := theirs + "/webhooks/" + id(page)
	eve.get(other).has(t, 404)
	for _, what := range []string{"/on", "/off", "/secret", "/delete"} {
		eve.post(other+what).has(t, 404)
	}
	if n := r.number(`SELECT COUNT(*) FROM developer_webhook WHERE state = 'off' AND off_why = 'new' AND old_secret = ''`); n != webhooksPerClient+1 {
		t.Errorf("somebody else changed one: %d are left as they were", n)
	}
	alice.did(app+"/delete", "confirm", "App")
	if n := r.number(`SELECT COUNT(*) FROM developer_webhook`); n != 0 {
		t.Errorf("%d webhooks of an app that is gone", n)
	}
}

// The API's page tells what to do, and whether there are any here.
func TestWebhooks_Documented(t *testing.T) {
	r := newRealm(t, nil)
	r.send("GET", "/apis/feed", "", nil).has(t, 200, `<h2 id="webhooks">Webhooks</h2>`, "<h2>What a webhook gets</h2>", "<code>webhook-signature</code>", "<code>POST</code> to your address",
		"&#34;nextCursor&#34;: &#34;48215&#34;", "Anything else", "Nothing is sent to webhooks here at the moment", "!Or have it sent")
	r.sendsWebhooks()
	r.send("GET", "/apis/feed", "", nil).has(t, 200, "Or have it sent to your software", "!Nothing is sent to webhooks")
	r.send("GET", "/apis/hiscores", "", nil).has(t, 200, "!webhook")

	t.Run("without the feed", func(t *testing.T) {
		r := newRealm(t, func(c *Config) { c.APIs.Feed = APIConfig{} })
		r.sendsWebhooks()
		alice := r.enter("alice")
		app := alice.app(alice.team("Team"), "App")
		alice.get(app).has(t, 200, "!Webhooks")
		alice.post(app+"/webhooks", "environment", "test", "address", "https://app.example.com/hook").has(t, 409)
	})
}
