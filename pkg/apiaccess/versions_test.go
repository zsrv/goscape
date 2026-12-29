package apiaccess

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// What holds when an API has two versions, which none has yet.
var (
	hiscoresV2   = Version{"hiscores", "Hiscores", 2, HiscoresRead}
	feedV2       = Version{"feed", "Event feed", 2, FeedRead}
	playerDataV2 = Version{"playerdata", "Player data", 2, ExperienceRead}
)

func pretend(t *testing.T, all ...Version) {
	t.Helper()
	for _, v := range all {
		t.Cleanup(Pretend(v))
	}
}

func (w *world) gateOf(v Version) *Gate {
	g := NewGate(w.db, v, 0, slog.New(slog.DiscardHandler))
	g.now = func() time.Time { return w.now }
	return g
}

func (w *world) grantAt(app, permission string, at time.Time) {
	w.t.Helper()
	w.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, reviewed, granted_at) VALUES ((SELECT id FROM developer_app WHERE public_id = ?), ?, 100, 1, ?)`, app, permission, at)
}

func TestVersion_Beside(t *testing.T) {
	if got := HiscoresV1.Beside(); len(got) != 0 {
		t.Errorf("%v", got)
	}
	undo := Pretend(hiscoresV2)
	if got := HiscoresV1.Beside(); !slices.Equal(got, []Version{hiscoresV2}) {
		t.Errorf("%v", got)
	}
	if got := hiscoresV2.Beside(); !slices.Equal(got, []Version{HiscoresV1}) {
		t.Errorf("%v", got)
	}
	if got := FeedV1.Beside(); len(got) != 0 {
		t.Errorf("another API's: %v", got)
	}
	undo()
	if slices.Contains(Versions(), hiscoresV2) {
		t.Error("it is still there")
	}
	if a, b := HiscoresV1.Slug(), hiscoresV2.Slug(); a != "hiscores" || b != "hiscores-v2" {
		t.Errorf("%s %s", a, b)
	}
}

// What a permission is good for is what its last version is.
func TestLasting(t *testing.T) {
	pretend(t, hiscoresV2)
	w := newWorld(t)
	is := func(when string, want Version, ends time.Time) {
		t.Helper()
		v, e, err := Lasting(t.Context(), w.db, w.db, HiscoresRead)
		if err != nil {
			t.Fatal(err)
		}
		if v != want || !e.Ends.Equal(ends) {
			t.Errorf("%s: %s until %v, want %s until %v", when, v, e.Ends, want, ends)
		}
	}
	day := 24 * time.Hour
	is("nothing ends", hiscoresV2, time.Time{})
	w.end(hiscoresV2, start.Add(9*day))
	is("the second does", HiscoresV1, time.Time{})
	w.end(HiscoresV1, start.Add(5*day))
	is("both do", hiscoresV2, start.Add(9*day))
	w.end(HiscoresV1, start.Add(10*day))
	is("the first later", HiscoresV1, start.Add(10*day))
	w.exec(`DELETE FROM api_ending WHERE version = 2`)
	is("the first does", hiscoresV2, time.Time{})
	if v, e, err := Lasting(t.Context(), w.db, w.db, "old:read"); err != nil || v.Major != 0 || e.IsDeprecated() {
		t.Errorf("of no API: %v %v %v", v, e, err)
	}
}

// Whoever has access to a version has it to the next, unasked. What is given
// after one was deprecated does not open that one.
func TestGate_Versions(t *testing.T) {
	pretend(t, hiscoresV2)
	w := newWorld(t)
	w.addApp("same")
	w.addApp("late")
	w.grantAt("app", HiscoresRead, start)
	v1, v2 := w.gateOf(HiscoresV1), w.gateOf(hiscoresV2)
	app := w.token("app-production")
	for name, g := range map[string]*Gate{"v1": v1, "v2": v2} {
		if got := code(t, g, app, Production); got != "" {
			t.Errorf("%s: %s", name, got)
		}
	}

	w.now = start.Add(time.Hour)
	w.end(HiscoresV1, start.Add(100*24*time.Hour))
	w.grantAt("same", HiscoresRead, w.now) // as it was being deprecated
	w.grantAt("late", HiscoresRead, w.now.Add(time.Millisecond))
	w.now = w.now.Add(time.Minute)
	for _, c := range []struct {
		client string
		env    Environment
		v1     string
	}{
		{"app-production", Production, ""}, {"same-production", Production, ""}, {"late-production", Production, CodePermissionMissing},
		{"late-test", Test, ""}, // which is open to everybody
	} {
		token := w.token(c.client)
		if got := code(t, v1, token, c.env); got != c.v1 {
			t.Errorf("%s, version 1: %q, want %q", c.client, got, c.v1)
		}
		if got := code(t, v2, token, c.env); got != "" {
			t.Errorf("%s, version 2: %q", c.client, got)
		}
	}
	_, err := v1.Admit(t.Context(), w.token("late-production"), Production, welcome)
	if r, ok := errors.AsType[*Refusal](err); !ok || r.Status != 403 || !strings.HasPrefix(r.Detail, "Version 1 was deprecated already when the app got its access") {
		t.Errorf("%v", err)
	}

	// A higher limit is not new access: it says nothing of when.
	w.exec(`UPDATE developer_grant SET per_minute = 200`)
	w.now = w.now.Add(lookAgain)
	if got := code(t, v1, w.token("app-production"), Production); got != "" {
		t.Errorf("with a higher limit: %q", got)
	}

	// The end of one is not the other's.
	w.now = start.Add(100 * 24 * time.Hour)
	token := w.token("app-production")
	if got := code(t, v1, token, Production); got != CodeVersionRetired {
		t.Errorf("over: %q", got)
	}
	if got := code(t, v2, token, Production); got != "" {
		t.Errorf("the other: %q", got)
	}
}

// Each version counts for itself.
func TestGate_VersionsUsage(t *testing.T) {
	pretend(t, hiscoresV2)
	w := newWorld(t)
	w.grantAt("app", HiscoresRead, start)
	v1, v2 := w.gateOf(HiscoresV1), w.gateOf(hiscoresV2)
	token := w.token("app-production")
	for range 2 { // written twice, so that it is added up
		code(t, v1, token, Production)
		for range 3 {
			code(t, v2, token, Production)
		}
		v1.write(t.Context())
		v2.write(t.Context())
	}
	for major, want := range map[int]int{1: 2, 2: 6} {
		if n := w.count(`SELECT COALESCE(SUM(requests), 0) FROM developer_usage WHERE permission = ? AND version = ?`, HiscoresRead, major); n != want {
			t.Errorf("version %d: %d, want %d", major, n, want)
		}
	}
	if n := w.count(`SELECT COUNT(*) FROM developer_usage`); n != 2 {
		t.Errorf("%d rows", n)
	}
}

// Webhooks are of one version of the feed.
func TestWebhooks_Versions(t *testing.T) {
	pretend(t, feedV2)
	w := newWorld(t)
	w.addApp("late")
	w.hook("one", "app-production", start, WebhookOn)
	w.hook("two", "app-production", start, WebhookOn)
	w.hook("late-one", "late-production", start, WebhookOn)
	w.hook("late-two", "late-production", start, WebhookOn)
	w.hook("late-test", "late-test", start, WebhookOn)
	w.exec(`UPDATE developer_webhook SET version = 2 WHERE public_id IN ('two', 'late-two')`)
	w.grantAt("app", FeedRead, start)
	w.end(FeedV1, start.Add(time.Hour))
	w.grantAt("late", FeedRead, start.Add(time.Second))
	is := func(when string, want ...string) {
		t.Helper()
		var got []string
		for _, h := range w.webhooks() {
			got = append(got, h.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", when, got, want)
		}
	}
	is("deprecated", "one", "two", "late-two", "late-test")
	w.now = start.Add(time.Hour)
	is("over", "two", "late-two")
}

func (w *world) asked(client, permission string, major, daysAgo, requests, refused int) {
	w.t.Helper()
	w.exec(`INSERT INTO developer_usage (client_id, permission, version, day, requests, refused) VALUES (?, ?, ?, ?, ?, ?)`,
		client, permission, major, w.now.AddDate(0, 0, -daysAgo).Format(time.DateOnly), requests, refused)
}

// An app has moved on when it uses another version and not this one any more.
// Its team is told of nothing.
func TestUsing(t *testing.T) {
	for name, c := range map[string]struct {
		does  func(w *world)
		moved bool
	}{
		"nothing": {func(*world) {}, false},
		"both": {func(w *world) {
			w.asked("app-production", FeedRead, 1, 6, 1, 0)
			w.asked("app-production", FeedRead, 2, 0, 9, 0)
		}, false},
		"the new one": {func(w *world) {
			w.asked("app-production", FeedRead, 1, 7, 9, 9)
			w.asked("app-production", FeedRead, 2, 6, 1, 0)
		}, true},
		"the new one long ago": {func(w *world) { w.asked("app-production", FeedRead, 2, 7, 9, 0) }, false},
		"the new one, which refuses it": {func(w *world) {
			w.asked("app-production", FeedRead, 2, 0, 0, 9)
		}, false},
		"the new one in the test environment": {func(w *world) { w.asked("app-test", FeedRead, 2, 0, 9, 0) }, false},
		"the old one in the test environment": {func(w *world) {
			w.asked("app-test", FeedRead, 1, 0, 1, 0)
			w.asked("app-production", FeedRead, 2, 0, 9, 0)
		}, false},
		"the old one, which refuses it": {func(w *world) {
			w.asked("app-production", FeedRead, 1, 0, 0, 1)
			w.asked("app-production", FeedRead, 2, 0, 9, 0)
		}, false},
		"another API": {func(w *world) {
			w.asked("app-production", HiscoresRead, 2, 0, 9, 0)
		}, false},
		"another API's first": {func(w *world) {
			w.asked("app-production", HiscoresRead, 1, 0, 9, 0)
			w.asked("app-production", FeedRead, 2, 0, 9, 0)
		}, true},
		"another app": {func(w *world) {
			w.asked("other-production", FeedRead, 1, 0, 9, 0)
			w.asked("app-production", FeedRead, 2, 0, 9, 0)
		}, true},
		"a webhook of the old one": {func(w *world) {
			w.asked("app-production", FeedRead, 2, 0, 9, 0)
			w.hook("h", "app-production", start, WebhookOn)
		}, false},
		"another app's webhook": {func(w *world) {
			w.asked("app-production", FeedRead, 2, 0, 9, 0)
			w.hook("h", "other-production", start, WebhookOn)
		}, true},
		"one that is off": {func(w *world) {
			w.asked("app-production", FeedRead, 2, 0, 9, 0)
			w.hook("h", "app-production", start, WebhookOff)
		}, true},
		"one of the new one": {func(w *world) {
			w.asked("app-production", FeedRead, 2, 0, 9, 0)
			w.hook("h", "app-production", start, WebhookOn)
			w.exec(`UPDATE developer_webhook SET version = 2`)
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			pretend(t, feedV2, hiscoresV2)
			w := newWorld(t)
			w.addApp("other")
			w.grantAt("app", FeedRead, start)
			w.now = start.Add(20 * 24 * time.Hour)
			w.end(FeedV1, start.Add(100*24*time.Hour))
			w.exec(`INSERT INTO developer_app (public_id, team_id, name, created_at) VALUES ('late', 1, 'late', ?)`, start)
			w.grantAt("late", FeedRead, w.now.Add(time.Second)) // has nothing to do with version 1
			// Somebody else, who gets no mail because their address is not verified.
			w.exec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at) VALUES ('b@example.com', 0, 'x', 'active', ?, ?)`, start, start)
			w.exec(`INSERT INTO developer_team (public_id, name, created_at) VALUES ('theirs', 'Theirs', ?)`, start)
			w.exec(`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) VALUES ('n', 2, 2, 'lead', ?)`, start)
			w.exec(`INSERT INTO developer_app (public_id, team_id, name, created_at) VALUES ('theirs', 2, 'theirs', ?)`, start)
			w.grantAt("theirs", FeedRead, start)
			c.does(w)
			for account, want := range map[int64]map[string]bool{0: {"app": c.moved, "theirs": false}, 1: {"app": c.moved}, 2: {"theirs": false}, 3: {}} {
				got, err := Using(t.Context(), w.db, w.now, FeedV1, account)
				if err != nil {
					t.Fatal(err)
				}
				if !maps.Equal(got, want) {
					t.Errorf("account %d: %v, want %v", account, got, want)
				}
			}
			if told := w.warn(); (len(told) == 0) != c.moved || !c.moved && told[0] != "a@example.com feed app deprecated" {
				t.Errorf("told: %q", told)
			}
		})
	}
}

// Moving on can be to the version before.
func TestUsing_Back(t *testing.T) {
	pretend(t, hiscoresV2)
	w := newWorld(t)
	w.grantAt("app", HiscoresRead, start)
	w.asked("app-production", HiscoresRead, 1, 0, 1, 0)
	for v, want := range map[Version]bool{HiscoresV1: false, hiscoresV2: true} {
		if got, err := Using(t.Context(), w.db, w.now, v, 0); err != nil || got["app"] != want {
			t.Errorf("%s: %v %v, want %v", v, got, err, want)
		}
	}
}

// The module of a version that is retired can be switched off, unless it
// serves another one.
func TestGate_RunRetired(t *testing.T) {
	w := newWorld(t)
	w.end(HiscoresV1, start)
	w.retire(HiscoresV1)
	for _, two := range []bool{false, true} {
		if two {
			pretend(t, hiscoresV2)
		}
		var log strings.Builder
		g := NewGate(w.db, HiscoresV1, 0, slog.New(slog.NewTextHandler(&log, nil)))
		ctx, cancel := context.WithCancel(t.Context())
		g.Ending(ctx)
		cancel()
		g.Run(ctx)
		if got := log.String(); !strings.Contains(got, "is retired and answers nothing") || strings.Contains(got, "can be switched off") == two {
			t.Errorf("another version: %v: %s", two, got)
		}
	}
}

// A player is asked as long as there is a version left to see it with, and
// what they said yes to is good for the next one.
func TestConsent_Versions(t *testing.T) {
	pretend(t, playerDataV2)
	w := newPlayers(t)
	g := w.gateOf(playerDataV2)
	before := w.connect("app-production", 1, playerID(2))
	w.end(PlayerDataV1, w.now)
	if got := code(t, w.gateOf(PlayerDataV1), before.Raw, Production); got != CodeVersionRetired {
		t.Errorf("version 1: %q", got)
	}
	w.retire(PlayerDataV1)
	if got := code(t, g, before.Raw, Production); got != "" {
		t.Errorf("the one from before: %q", got)
	}
	after := w.connect("app-test", 1, MadeUpPlayers[0].ID)
	if got := code(t, g, after.Raw, Test); got != "" {
		t.Errorf("a new one: %q", got)
	}
}
