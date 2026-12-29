package apiaccess

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func (w *world) hook(id, client string, due time.Time, state WebhookState) {
	w.t.Helper()
	w.exec(`INSERT INTO developer_webhook (public_id, client_id, url, types, secret, state, off_why, due_at, created_at) VALUES (?, ?, ?, 'LevelUp PlayerDeleted', ?, ?, 'new', ?, ?)`,
		id, client, "https://"+id+".example/", "s-"+id, string(state), due, start)
}

func (w *world) webhooks() (out []Webhook) {
	w.t.Helper()
	out, err := Webhooks(w.t.Context(), w.db, w.now)
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (w *world) allowFeed(app string, perMinute int) {
	w.t.Helper()
	w.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, granted_at) VALUES ((SELECT id FROM developer_app WHERE public_id = ?), ?, ?, ?)`, app, FeedRead, perMinute, start)
}

// The rules are those for an app that asks.
func TestWebhooks_Whose(t *testing.T) {
	w := newWorld(t)
	w.hook("test", "app-test", start, WebhookOn)
	w.hook("live", "app-production", start.Add(-time.Second), WebhookOn)
	w.hook("later", "app-test", start.Add(time.Second), WebhookOn)
	w.hook("off", "app-test", start, WebhookOff)
	w.hook("asked", "app-test", start.Add(-time.Minute), WebhookChecking)
	is := func(want ...string) {
		t.Helper()
		var got []string
		for _, h := range w.webhooks() {
			got = append(got, h.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	is("asked", "test")
	w.grant("app", 100, true) // to the hiscores
	is("asked", "test")
	w.allowFeed("app", 100)
	is("asked", "live", "test")
	w.now = w.now.Add(time.Second)
	is("asked", "live", "test", "later")
	w.exec(`UPDATE developer_app SET paused_at = ?`, start)
	is()
	w.exec(`UPDATE developer_app SET paused_at = NULL`)
	w.exec(`UPDATE portal_account SET status = 'disabled'`)
	is()
}

func TestWebhooks_What(t *testing.T) {
	w := newWorld(t)
	w.allowFeed("app", 6)
	w.hook("live", "app-production", start, WebhookOn)
	w.hook("test", "app-test", start, WebhookChecking)
	w.exec(`UPDATE developer_webhook SET old_secret = 'old', old_until = ?`, start.Add(time.Hour))
	w.exec(`UPDATE developer_webhook SET types = '', on_since = ?, sent_to = 7, batch_to = 9, tries = 3, failing_since = ? WHERE public_id = 'live'`, start.Add(-time.Hour), start.Add(-time.Minute))
	got := w.webhooks()
	for i := range got { // where a time is from is no matter
		got[i].OnSince, got[i].FailingSince = got[i].OnSince.UTC(), got[i].FailingSince.UTC()
	}
	want := []Webhook{
		{ID: "live", Team: "team", Environment: Production, URL: "https://live.example/", Types: []string{}, Secrets: []string{"s-live", "old"}, State: WebhookOn,
			OnSince: start.Add(-time.Hour), SentTo: 7, BatchTo: 9, Tries: 3, FailingSince: start.Add(-time.Minute), Pause: 10 * time.Second},
		{ID: "test", Team: "team", Environment: Test, URL: "https://test.example/", Types: []string{"LevelUp", "PlayerDeleted"}, Secrets: []string{"s-test", "old"}, State: WebhookChecking, Pause: time.Second},
	}
	if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	w.now = start.Add(time.Hour)
	w.exec(`UPDATE developer_grant SET per_minute = 1000`)
	for _, h := range w.webhooks() {
		if len(h.Secrets) != 1 || h.Pause != time.Second {
			t.Errorf("%+v", h)
		}
	}
}

// What is noted about a webhook that is somewhere else by now changes nothing.
func TestWebhooks_Overtaken(t *testing.T) {
	w := newWorld(t)
	ctx, db := t.Context(), w.db
	w.hook("w", "app-test", start, WebhookOn)
	w.exec(`UPDATE developer_webhook SET sent_to = 10`)
	old := Webhook{ID: "w", SentTo: 5}
	for what, err := range map[string]error{
		"checked":   WebhookChecked(ctx, db, old, w.now, 1, ""),
		"refused":   WebhookChecked(ctx, db, old, w.now, 1, "x"),
		"delivered": WebhookDelivered(ctx, db, old, w.now, 6),
		"passed":    WebhookPassed(ctx, db, old, 6),
		"failed":    WebhookFailed(ctx, db, old, w.now, 5, 6, "x", w.now),
		"cut off":   WebhookCutOff(ctx, db, old, 5, 6),
	} {
		if err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	if got := w.webhooks()[0]; got.State != WebhookOn || got.SentTo != 10 || got.BatchTo != 0 || got.Tries != 0 || !got.FailingSince.IsZero() || !got.OnSince.IsZero() {
		t.Errorf("%+v", got)
	}
}
