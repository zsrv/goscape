package feed

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/zsrv/goscape/pkg/apiaccess"
	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/openapitest"
	"github.com/zsrv/goscape/pkg/webhook"
)

// sent is a request that the other side got.
type sent struct {
	at    time.Time
	to    webhook.Target
	id    string
	check bool
	delivery
}

// others are the servers that webhooks lead to.
type others struct {
	mu    sync.Mutex
	got   []sent
	reply func(ctx context.Context, s sent) error // nil answers everything well
}

func (o *others) take(ctx context.Context, to webhook.Target, id string, body []byte, check bool) error {
	s := sent{at: time.Now(), to: to, id: id, check: check}
	if err := json.Unmarshal(body, &s.delivery); err != nil {
		return err
	}
	o.mu.Lock()
	o.got = append(o.got, s)
	reply := o.reply
	o.mu.Unlock()
	if reply == nil {
		return nil
	}
	return reply(ctx, s)
}

func (o *others) Send(ctx context.Context, to webhook.Target, id string, body []byte) error {
	return o.take(ctx, to, id, body, false)
}

func (o *others) Check(ctx context.Context, to webhook.Target, id string, body []byte) error {
	return o.take(ctx, to, id, body, true)
}

// answer is what they say from now on.
func (o *others) answer(reply func(ctx context.Context, s sent) error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.reply = reply
}

// new are the requests since the last time.
func (o *others) new() []sent {
	synctest.Wait()
	o.mu.Lock()
	defer o.mu.Unlock()
	got := o.got
	o.got = nil
	return got
}

func fails(status int) func(context.Context, sent) error {
	return func(context.Context, sent) error { return &webhook.Failure{Text: fmt.Sprintf("status %d", status)} }
}

// sending is a live feed with webhooks.
type sending struct {
	*live
	out *others
	cfg Config
	// reads is how long it takes to find out which webhooks are due.
	reads time.Duration
}

func newSending(t *testing.T) *sending {
	t.Helper()
	return &sending{live: newLive(t, nil), out: &others{}, cfg: defaultConfig()}
}

// sender starts a process that sends, and returns how to stop it.
func (s *sending) sender() (stop func()) {
	s.t.Helper()
	var apis []*api
	for _, a := range s.apis {
		apis = append(apis, a)
	}
	p, err := newSender(s.cfg, s.db, apis, s.out, noopLogger())
	if err != nil {
		s.t.Fatal(err)
	}
	p.due = func(ctx context.Context, db *gamedb.DB, now time.Time) ([]apiaccess.Webhook, error) {
		list, err := apiaccess.Webhooks(ctx, db, now)
		time.Sleep(s.reads)
		return list, err
	}
	ctx, cancel := context.WithCancel(s.t.Context())
	done := make(chan struct{})
	go func() { defer close(done); p.run(ctx) }()
	stop = sync.OnceFunc(func() { cancel(); <-done })
	s.t.Cleanup(stop)
	return stop
}

// hook sets up a webhook as the portal does, to be checked.
func (s *sending) hook(id string, env apiaccess.Environment, types string) {
	s.t.Helper()
	now := time.Now().UTC()
	s.exec(`INSERT INTO developer_webhook (public_id, client_id, url, types, secret, state, off_why, due_at, created_at) VALUES (?, ?, ?, ?, ?, 'checking', 'new', ?, ?)`,
		id, string(env), "https://"+id+".example/", types, "secret-"+id, now, now)
}

// ages has d pass for the webhooks alone. Everything here looks at the
// database every second, so to wait for days takes minutes.
func (s *sending) ages(d time.Duration) {
	s.t.Helper()
	for _, column := range []string{"due_at", "failing_since", "on_since", "old_until"} {
		var at sql.NullTime
		if err := s.db.QueryRowContext(s.t.Context(), `SELECT `+column+` FROM developer_webhook`).Scan(&at); err != nil {
			s.t.Fatal(err)
		}
		if at.Valid {
			s.exec(`UPDATE developer_webhook SET `+column+` = ?`, at.Time.Add(-d))
		}
	}
}

// due is when there is another attempt.
func (s *sending) due() (at time.Time) {
	s.t.Helper()
	synctest.Wait()
	if err := s.db.QueryRowContext(s.t.Context(), `SELECT due_at FROM developer_webhook`).Scan(&at); err != nil {
		s.t.Fatal(err)
	}
	return at
}

// state is what the team sees of a webhook.
type state struct {
	state, why, problem string
	tries, delivered    int
	sentTo              int64
}

func (s *sending) state(id string) (st state) {
	s.t.Helper()
	synctest.Wait()
	if err := s.db.QueryRowContext(s.t.Context(), s.db.Rebind(`SELECT state, off_why, problem, tries, delivered, COALESCE(sent_to, -1) FROM developer_webhook WHERE public_id = ?`), id).
		Scan(&st.state, &st.why, &st.problem, &st.tries, &st.delivered, &st.sentTo); err != nil {
		s.t.Fatal(err)
	}
	return st
}

func (s *sending) isState(id string, want state) {
	s.t.Helper()
	if got := s.state(id); got != want {
		s.t.Errorf("%s: %+v, want %+v", id, got, want)
	}
}

// soon is long enough for what has happened to be sent: the hub looks at the
// feed, and then the sender at the hub.
func soon() {
	time.Sleep(soonIs)
	synctest.Wait()
}

const soonIs = 3*pollEvery + 10*time.Millisecond

// told are the events in some requests: "x 1-3: 2 3" for each.
func told(list []sent) string {
	var out []string
	for _, s := range list {
		id := strings.TrimPrefix(s.to.URL, "https://")
		id, _, _ = strings.Cut(id, ".")
		what := strings.TrimPrefix(s.id, id+"-")
		if s.check {
			what = "check"
		}
		for i, e := range s.Events {
			if i == 0 {
				what += ":"
			}
			what += " " + e.ID
		}
		out = append(out, id+" "+what)
	}
	return strings.Join(out, ", ")
}

func (s *sending) isTold(want string) []sent {
	s.t.Helper()
	got := s.out.new()
	if told(got) != want {
		s.t.Errorf("sent %q, want %q", told(got), want)
	}
	return got
}

func TestWebhooks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.up(1, 20)
		soon()
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		got := s.isTold("a check")
		if len(got[0].Events) != 0 || got[0].Events == nil || got[0].NextCursor != "1" || !slices.Equal(got[0].to.Secrets, []string{"secret-a"}) {
			t.Errorf("the check: %+v", got[0])
		}
		// It is told what happens from now on.
		s.isState("a", state{state: "on", sentTo: 1})
		soon()
		s.isTold("")

		s.up(1, 21)
		s.up(2, 22)
		soon()
		got = s.isTold("a 1-3: 2 3")
		if got[0].NextCursor != "3" || got[0].Events[0].LevelUp.Level != 21 || *got[0].Events[1].Player.Name != "Durial321" {
			t.Errorf("%+v", got[0].delivery)
		}
		s.isState("a", state{state: "on", sentTo: 3, delivered: 1})
		soon()
		s.isTold("")
		s.up(1, 22)
		soon()
		s.isTold("a 3-4: 4")

		// What it is sent is what the document says.
		doc := openapitest.Load(t, openAPISpec)
		body, err := json.Marshal(got[0].delivery)
		if err != nil {
			t.Fatal(err)
		}
		doc.Validate(t, "delivery", doc.At(t, "x-webhooks", "events", "post", "requestBody", "content", "application/json", "schema"), openapitest.Decode(t, body))
	})
}

// What could not be delivered is tried again, as the same delivery, and
// nothing new before it has arrived.
func TestWebhooks_TriesAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.isTold("a check")
		s.out.answer(fails(500))
		s.up(1, 20)
		s.up(2, 20)
		soon()
		s.isTold("a 0-2: 1 2")
		s.isState("a", state{state: "on", problem: "status 500", tries: 1})
		s.up(1, 21)
		for i, want := range append(waits, time.Hour, time.Hour) {
			left := time.Until(s.due())
			if left < want-soonIs || left > want+want/10 {
				t.Errorf("attempt %d comes after %v, want %v and a little", i+2, left, want)
			}
			s.ages(left - 3*pollEvery)
			time.Sleep(2 * pollEvery)
			s.isTold("")
			soon()
			s.isTold("a 0-2: 1 2")
			s.isState("a", state{state: "on", problem: "status 500", tries: i + 2})
		}

		// One of the two players is not to be told of any more.
		s.exec(`UPDATE account SET feed_hidden = 1 WHERE id = 1`)
		s.exec(`DELETE FROM feed_event WHERE account_id = 1 AND seq = 1`)
		s.up(2, 21)
		s.out.answer(nil)
		s.ages(2 * time.Hour)
		soon()
		s.isTold("a 0-2: 2, a 2-4: 4")
		s.isState("a", state{state: "on", sentTo: 4, delivered: 2})
	})
}

// aPage is a feed that answers with one page, whatever it is asked.
type aPage struct {
	source
	page events.Page
}

func (a aPage) read(context.Context, int64, events.Filter, int) (events.Page, error) {
	return a.page, nil
}

// Another attempt has what the first one had, as far as it may still be told.
// There may be more to read by then, and also less at a time: whoever lets
// their character into the feed again has their old events back in it.
func TestNext_Again(t *testing.T) {
	page := events.Page{Next: 7, Events: []events.Event{{Seq: 3}, {Seq: 5}, {Seq: 7}}}
	for _, tt := range []struct {
		batchTo, to int64
		events      int
	}{
		{0, 7, 3}, {2, 7, 3}, {5, 5, 2}, {6, 6, 2}, {7, 7, 3}, {9, 7, 3},
	} {
		list, to, err := (*sender)(nil).next(t.Context(), apiaccess.Webhook{BatchTo: tt.batchTo}, aPage{page: page}, 2)
		if err != nil || to != tt.to || len(list) != tt.events {
			t.Errorf("up to %d the last time: %d events up to %d, %v", tt.batchTo, len(list), to, err)
		}
	}
}

// When nobody is left of a delivery that failed, there is nothing to repeat.
func TestWebhooks_NobodyLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.out.answer(fails(500))
		s.up(1, 20)
		soon()
		s.isTold("a check, a 0-1: 1")
		s.exec(`UPDATE account SET feed_hidden = 1 WHERE id = 1`)
		s.up(2, 20)
		s.out.answer(nil)
		time.Sleep(time.Minute)
		s.isTold("a 1-2: 2")
	})
}

func TestWebhooks_GivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.out.answer(fails(503))
		s.up(1, 20)
		soon()
		s.ages(apiaccess.WebhookGivesUp - time.Minute)
		soon()
		s.isState("a", state{state: "on", problem: "status 503", tries: 2})
		s.ages(time.Minute)
		soon()
		s.isState("a", state{state: "off", why: "failing", problem: "status 503", tries: 3})
		s.isTold("a check, a 0-1: 1, a 0-1: 1, a 0-1: 1")
		s.ages(5 * time.Hour)
		soon()
		s.isTold("")

		// Turned on again, it has as long as before.
		on := func() {
			s.exec(`UPDATE developer_webhook SET state = 'checking', due_at = ?`, time.Now().UTC())
		}
		s.out.answer(func(_ context.Context, g sent) error {
			if g.check {
				return nil
			}
			return &webhook.Failure{Text: "status 503"}
		})
		on()
		soon()
		s.isTold("a check, a 0-1: 1")
		s.isState("a", state{state: "on", problem: "status 503", tries: 1})
		s.exec(`UPDATE developer_webhook SET state = 'off'`)

		// It goes on where it was.
		s.up(1, 21)
		s.out.answer(nil)
		on()
		soon()
		s.isTold("a check, a 0-1: 1, a 1-2: 2")
		s.isState("a", state{state: "on", sentTo: 2, delivered: 2})

		// What has gone well in between counts: failing for three days is
		// failing without a break.
		s.out.answer(fails(503))
		s.up(1, 22)
		soon()
		s.ages(apiaccess.WebhookGivesUp / 2)
		s.out.answer(nil)
		soon()
		s.isState("a", state{state: "on", sentTo: 3, delivered: 3})
		s.out.answer(fails(503))
		s.up(1, 23)
		soon()
		s.ages(apiaccess.WebhookGivesUp * 3 / 4)
		soon()
		s.isState("a", state{state: "on", problem: "status 503", tries: 2, sentTo: 3, delivered: 3})
	})
}

func TestWebhooks_Gone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.out.answer(func(context.Context, sent) error { return &webhook.Failure{Text: "status 410", Gone: true} })
		s.up(1, 20)
		soon()
		s.isTold("a check, a 0-1: 1")
		s.isState("a", state{state: "off", why: "gone", problem: "status 410", tries: 1})
		s.ages(2 * time.Hour)
		soon()
		s.isTold("")
	})
}

func TestWebhooks_AsksToWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.out.answer(func(context.Context, sent) error { return &webhook.Failure{Text: "x", RetryAfter: 20 * time.Minute} })
		s.up(1, 20)
		soon()
		s.isTold("a check, a 0-1: 1")
		if left := time.Until(s.due()); left < 20*time.Minute-soonIs || left > 22*time.Minute {
			t.Errorf("tried again after %v", left)
		}
	})
}

func TestWait(t *testing.T) {
	for _, tt := range []struct {
		tries int
		asked time.Duration
		want  time.Duration
	}{
		{0, 0, 5 * time.Second}, {1, 0, 30 * time.Second}, {5, 0, time.Hour}, {500, 0, time.Hour},
		{0, time.Minute, time.Minute}, {4, time.Minute, 30 * time.Minute}, {0, 100 * time.Hour, time.Hour},
	} {
		different := map[time.Duration]bool{}
		for range 100 {
			got := wait(tt.tries, tt.asked)
			if got < tt.want || got >= tt.want+tt.want/10 {
				t.Errorf("%+v: %v", tt, got)
			}
			different[got] = true
		}
		if len(different) < 50 {
			t.Errorf("%+v: those that failed together are tried again together", tt)
		}
	}
}

// An address that does not pass the check gets nothing.
func TestWebhooks_CheckFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.out.answer(func(context.Context, sent) error { return &webhook.Failure{Text: "no such thing", Gone: true} })
		s.hook("a", apiaccess.Production, "")
		s.up(1, 20)
		soon()
		s.isTold("a check")
		s.isState("a", state{state: "off", why: "check", problem: "no such thing", sentTo: -1})
		time.Sleep(time.Minute)
		s.isTold("")

		// Asked for again and again, it is checked every few seconds.
		var at []time.Time
		for range 60 {
			s.exec(`UPDATE developer_webhook SET state = 'checking'`)
			time.Sleep(time.Second)
			for _, g := range s.out.new() {
				at = append(at, g.at)
			}
		}
		if len(at) < 4 || len(at) > 7 {
			t.Errorf("%d checks in a minute", len(at))
		}
		for i := range len(at) - 1 {
			if d := at[i+1].Sub(at[i]); d < apiaccess.CheckAgainAfter {
				t.Errorf("checked again after %v", d)
			}
		}
	})
}

// Nothing is sent for an app that could not ask either.
func TestWebhooks_Access(t *testing.T) {
	for name, stop := range map[string][2]string{
		"paused":              {`UPDATE developer_app SET paused_at = '2026-01-01 00:00:00'`, `UPDATE developer_app SET paused_at = NULL`},
		"nobody looks after":  {`UPDATE portal_account SET status = 'disabled'`, `UPDATE portal_account SET status = 'active'`},
		"no access":           {`UPDATE developer_grant SET permission = 'hiscores:read'`, `UPDATE developer_grant SET permission = 'feed:read'`},
		"turned off meantime": {`UPDATE developer_webhook SET state = 'off'`, `UPDATE developer_webhook SET state = 'on'`},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newSending(t)
				s.sender()
				s.hook("a", apiaccess.Production, "")
				soon()
				s.isTold("a check")
				s.exec(stop[0])
				s.up(1, 20)
				soon()
				s.isTold("")
				if name != "turned off meantime" {
					s.hook("b", apiaccess.Production, "")
					soon()
					s.isTold("")
				}
				s.exec(stop[1])
				soon()
				if got := told(s.out.new()); !strings.Contains(got, "a 0-1: 1") {
					t.Errorf("then sent %q", got)
				}
			})
		})
	}
}

// The test environment needs no access, has its own events, and stops by
// itself.
func TestWebhooks_Test(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.exec(`DELETE FROM developer_grant`)
		s.hook("a", apiaccess.Test, "")
		s.up(1, 20)
		time.Sleep(time.Minute)
		got := s.out.new()
		if n := len(got); n < 11 || n > 14 {
			t.Errorf("%d requests in the first minute: %s", n, told(got))
		}
		for _, g := range got[1:] {
			if len(g.Events) != 1 || !strings.HasPrefix(*g.Events[0].Player.Name, "Tester") && !strings.HasPrefix(*g.Events[0].Player.Name, "Leaver") {
				t.Errorf("%+v", g.delivery)
			}
		}
		s.ages(apiaccess.TestWebhookFor - 2*time.Minute)
		time.Sleep(30 * time.Second)
		if st := s.state("a"); st.state != "on" {
			t.Errorf("before the day is over: %+v", st)
		}
		time.Sleep(30*time.Second + soonIs)
		if st := s.state("a"); st.state != "off" || st.why != "day" || st.problem != "" {
			t.Errorf("after a day: %+v", st)
		}
		s.out.new()
		time.Sleep(time.Minute)
		s.isTold("")
	})
}

// A webhook of the game's own events has no such end.
func TestWebhooks_StaysOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.ages(100 * 24 * time.Hour)
		s.up(1, 20)
		soon()
		s.isTold("a check, a 0-1: 1")
	})
}

// Some types only: the place moves on with what is not wanted, and is written
// down now and then.
func TestWebhooks_SomeOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		stop := s.sender()
		s.hook("a", apiaccess.Production, "PlayerDeleted")
		s.hook("b", apiaccess.Production, "LevelUp PlayerDeleted")
		soon()
		if got := s.out.new(); len(got) != 2 {
			t.Errorf("sent %q", told(got))
		}
		s.up(1, 20)
		soon()
		s.isTold("b 0-1: 1")
		s.isState("a", state{state: "on", sentTo: 1})
		for range 20 {
			s.up(1, 21)
			time.Sleep(time.Second)
		}
		s.out.new()
		s.isState("a", state{state: "on", sentTo: 1})
		time.Sleep(notedAfter)
		s.up(1, 22)
		soon()
		s.isState("a", state{state: "on", sentTo: 22})
		s.up(1, 23)
		soon()

		// Another process goes on from what is written down.
		stop()
		s.sender()
		s.out.new()
		s.exec(`UPDATE feed_event SET type = 'PlayerDeleted' WHERE seq = 23`)
		s.up(1, 24)
		soon()
		if got := s.out.new(); len(got) != 2 || told(got[:1]) != "a 22-24: 23" && told(got[1:]) != "a 22-24: 23" {
			t.Errorf("sent %q", told(got))
		}
	})
}

// Much at once comes in several deliveries, one after the other.
func TestWebhooks_MuchAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.out.new()
		s.out.answer(func(context.Context, sent) error { time.Sleep(3 * time.Second); return nil })
		for range 250 {
			s.up(1, 20)
		}
		time.Sleep(time.Minute)
		got := s.out.new()
		if len(got) != 3 {
			t.Fatalf("%d deliveries", len(got))
		}
		next := 1
		for i, g := range got {
			for _, e := range g.Events {
				if e.ID != fmt.Sprint(next) {
					t.Fatalf("event %s came where %d should", e.ID, next)
				}
				next++
			}
			if i > 0 && g.at.Sub(got[i-1].at) < 4*time.Second {
				t.Errorf("delivery %d came while the one before was under way, or right after", i+1)
			}
		}
		if next != 251 || got[0].NextCursor != "100" {
			t.Errorf("up to %d, the first up to %s", next-1, got[0].NextCursor)
		}
	})
}

// A delivery that ends while the sender finds out what is due is not made
// again, though what the sender has read is from before.
func TestWebhooks_EndsMeanwhile(t *testing.T) {
	for name, reply := range map[string]error{"arrived": nil, "failed": &webhook.Failure{Text: "status 500"}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newSending(t)
				s.reads = pollEvery / 2
				s.sender()
				s.hook("a", apiaccess.Production, "")
				soon()
				s.out.new()
				// It begins half a second after the sender has begun to look, and
				// ends in the first half of another one.
				s.out.answer(func(context.Context, sent) error { time.Sleep(3*pollEvery - pollEvery/4); return reply })
				s.up(1, 20)
				time.Sleep(3 * pollEvery)
				s.up(1, 21) // is not to come with the first one again
				time.Sleep(pollEvery + pollEvery/2)
				got := s.out.new()
				if len(got) != 1 {
					t.Fatalf("%s", told(got))
				}
			})
		})
	}
}

// No more deliveries a minute than the app may make requests.
func TestWebhooks_Limit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.exec(`UPDATE developer_grant SET per_minute = 6`)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.out.new()
		for range 60 {
			s.up(1, 20)
			time.Sleep(time.Second)
		}
		if n := len(s.out.new()); n < 5 || n > 6 {
			t.Errorf("%d deliveries in a minute", n)
		}
	})
}

// Back after so long that some events are gone, it begins with those there are.
func TestWebhooks_LongAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.exec(`UPDATE developer_webhook SET state = 'off'`)
		s.up(1, 20)
		s.exec(`UPDATE feed_event SET stored_at = ?`, time.Now().UTC().Add(-events.Keep-time.Hour))
		s.up(1, 21)
		s.up(1, 22)
		if err := events.Tidy(t.Context(), s.db, time.Now()); err != nil {
			t.Fatal(err)
		}
		s.exec(`UPDATE developer_webhook SET state = 'on'`)
		soon()
		s.isTold("a check, a 0-3: 2 3")
	})
}

// The database was put back to an earlier time: its numbers begin again.
func TestWebhooks_AnotherDatabase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.exec(`UPDATE developer_webhook SET sent_to = 1000`)
		soon()
		s.isState("a", state{state: "on", sentTo: 0})
		s.up(1, 20)
		soon()
		s.isTold("a check, a 0-1: 1")
	})
}

// Two processes: one sends, and the other takes over.
func TestWebhooks_OneSends(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		stop := s.sender()
		soon()
		stop2 := s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.isTold("a check")
		for i := range 30 {
			s.up(1, 20)
			soon()
			s.isTold(fmt.Sprintf("a %d-%d: %d", i, i+1, i+1))
		}

		// One that stops lets the other one know.
		stop()
		s.up(1, 20)
		time.Sleep(sayEvery + 2*pollEvery)
		s.isTold("a 30-31: 31")

		// One that is suddenly gone is waited for.
		stop2()
		s.exec(`UPDATE feed_state SET sender = 'somebody', sender_until = ?`, time.Now().UTC().Add(sendsFor))
		s.sender()
		s.up(1, 20)
		time.Sleep(sendsFor - pollEvery)
		s.isTold("")
		time.Sleep(sayEvery + 2*pollEvery)
		s.isTold("a 31-32: 32")
	})
}

// A process that cannot say that it is there stops sending before another one
// may begin.
func TestWebhooks_LosesTouch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.isTold("a check")
		// It has been taken from it, however that came to be.
		s.exec(`UPDATE feed_state SET sender = 'another', sender_until = ?`, time.Now().UTC().Add(time.Hour))
		time.Sleep(sayEvery + pollEvery)
		s.up(1, 20)
		time.Sleep(time.Minute)
		s.isTold("")
	})
}

// Servers that take long do not hold up those of other people.
func TestWebhooks_Room(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		now := time.Now().UTC()
		s.exec(`INSERT INTO developer_team (public_id, name, created_at) VALUES ('t2', 'T', ?)`, now)
		s.exec(`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) VALUES ('m2', 2, 1, 'lead', ?)`, now)
		s.exec(`INSERT INTO developer_app (public_id, team_id, name, created_at) VALUES ('app2', 2, 'B', ?)`, now)
		s.exec(`INSERT INTO developer_client (client_id, app_id, environment) VALUES ('second', 2, 'test')`)
		var most, open int
		s.out.answer(func(_ context.Context, g sent) error {
			if strings.Contains(g.to.URL, "slow") {
				s.out.mu.Lock()
				open++
				most = max(most, open)
				s.out.mu.Unlock()
				time.Sleep(15 * time.Second)
				s.out.mu.Lock()
				open--
				s.out.mu.Unlock()
			}
			return nil
		})
		for i := range 3 * sendingPerTeam {
			s.hook(fmt.Sprintf("slow%d", i), apiaccess.Test, "")
		}
		s.exec(`INSERT INTO developer_webhook (public_id, client_id, url, types, secret, state, off_why, due_at, created_at) VALUES ('quick', 'second', 'https://quick.example/', '', 'x', 'checking', 'new', ?, ?)`, now, now)
		s.sender()
		time.Sleep(3 * time.Second)
		if got := told(s.out.new()); !strings.Contains(got, "quick check") {
			t.Errorf("the quick one waits: %s", got)
		}
		time.Sleep(2 * time.Minute)
		s.out.mu.Lock()
		defer s.out.mu.Unlock()
		if most != sendingPerTeam {
			t.Errorf("%d at once for one team, want %d", most, sendingPerTeam)
		}
	})
}

func TestBegin(t *testing.T) {
	s := &sender{busy: map[string]bool{}, teams: map[string]int{}}
	n := 0
	for i := range 3 * sendingMost {
		if s.begin(apiaccess.Webhook{ID: fmt.Sprint(i), Team: fmt.Sprint(i % 50)}) {
			n++
		}
	}
	if n != sendingMost {
		t.Errorf("%d at once, want %d", n, sendingMost)
	}
	s.end(apiaccess.Webhook{ID: "0", Team: "0"})
	if s.begin(apiaccess.Webhook{ID: "1", Team: "1"}) {
		t.Error("two at once for one webhook")
	}
	if !s.begin(apiaccess.Webhook{ID: "0", Team: "0"}) {
		t.Error("no room where there is some")
	}
}

// A process that is stopped while it is sending: the next one sends the same.
func TestWebhooks_Stopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		stop := s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.isTold("a check")
		s.out.answer(func(ctx context.Context, _ sent) error { <-ctx.Done(); return ctx.Err() })
		s.up(1, 20)
		soon()
		stop()
		s.isTold("a 0-1: 1")
		s.isState("a", state{state: "on"})
		s.up(1, 21)
		s.out.answer(nil)
		s.sender()
		soon()
		soon()
		s.isTold("a 0-1: 1, a 1-2: 2")
	})
}

func TestWebhooks_StoppedChecking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		stop := s.sender()
		s.out.answer(func(ctx context.Context, _ sent) error { <-ctx.Done(); return ctx.Err() })
		s.hook("a", apiaccess.Production, "")
		soon()
		stop()
		s.isState("a", state{state: "checking", why: "new", sentTo: -1})
		s.out.answer(nil)
		s.sender()
		soon()
		s.isTold("a check, a check")
		s.isState("a", state{state: "on"})
	})
}

// What the team does while something is being sent stays done.
func TestWebhooks_TurnedOffMeanwhile(t *testing.T) {
	for _, err := range []error{nil, &webhook.Failure{Text: "x"}, &webhook.Failure{Text: "x", Gone: true}} {
		t.Run(fmt.Sprint(err), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newSending(t)
				s.sender()
				s.hook("a", apiaccess.Production, "")
				s.hook("gone", apiaccess.Production, "")
				soon()
				s.out.new()
				s.out.answer(func(context.Context, sent) error { time.Sleep(10 * time.Second); return err })
				s.up(1, 20)
				soon()
				s.exec(`UPDATE developer_webhook SET state = 'off', off_why = 'team' WHERE public_id = 'a'`)
				s.exec(`DELETE FROM developer_webhook WHERE public_id = 'gone'`)
				time.Sleep(time.Minute)
				if st := s.state("a"); st.state != "off" || st.why != "team" {
					t.Errorf("%+v", st)
				}
				if n := len(s.out.new()); n != 2 {
					t.Errorf("%d requests", n)
				}
				// The same with a check.
				s.out.answer(func(context.Context, sent) error { time.Sleep(10 * time.Second); return err })
				s.exec(`UPDATE developer_webhook SET state = 'checking', due_at = ? WHERE public_id = 'a'`, time.Now().UTC())
				soon()
				s.exec(`UPDATE developer_webhook SET state = 'off', off_why = 'team' WHERE public_id = 'a'`)
				time.Sleep(time.Minute)
				if st := s.state("a"); st.state != "off" || st.why != "team" {
					t.Errorf("after the check: %+v", st)
				}
			})
		})
	}
}

func TestWebhooks_OldSecret(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.out.new()
		s.exec(`UPDATE developer_webhook SET secret = 'new', old_secret = 'old', old_until = ?`, time.Now().UTC().Add(apiaccess.OldSecretFor))
		s.up(1, 20)
		soon()
		if got := s.out.new(); !slices.Equal(got[0].to.Secrets, []string{"new", "old"}) {
			t.Errorf("signed with %q", got[0].to.Secrets)
		}
		s.ages(apiaccess.OldSecretFor)
		s.up(1, 21)
		soon()
		if got := s.out.new(); !slices.Equal(got[0].to.Secrets, []string{"new"}) {
			t.Errorf("a day later signed with %q", got[0].to.Secrets)
		}
	})
}

// An error that is not the other side's changes nothing for the team.
func TestWebhooks_OurError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSending(t)
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.out.answer(func(context.Context, sent) error { return errors.New("not a secret") })
		s.up(1, 20)
		soon()
		s.isState("a", state{state: "on"})
		s.out.answer(nil)
		s.out.new()
		soon()
		s.isTold("a 0-1: 1")
	})
}

func TestWebhooks_Metrics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := sdkmetric.NewManualReader()
		s := newSending(t)
		s.cfg.Meter = sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
		s.sender()
		s.hook("a", apiaccess.Production, "")
		soon()
		s.up(1, 20)
		soon()
		s.out.answer(fails(500))
		s.up(1, 21)
		time.Sleep(10 * time.Second)

		var rm metricdata.ResourceMetrics
		if err := reader.Collect(t.Context(), &rm); err != nil {
			t.Fatal(err)
		}
		got := map[string]int64{}
		for _, m := range rm.ScopeMetrics[0].Metrics {
			for _, p := range m.Data.(metricdata.Sum[int64]).DataPoints {
				key := m.Name
				for _, k := range []attribute.Key{"goscape.api.name", "goscape.api.environment", "goscape.api.result"} {
					v, _ := p.Attributes.Value(k)
					key += " " + v.AsString()
				}
				got[key] = p.Value
			}
		}
		if fmt.Sprint(got) != "map[goscape.api.deliveries feed production delivered:1 goscape.api.deliveries feed production failed:2]" {
			t.Errorf("%v", got)
		}
	})
}
