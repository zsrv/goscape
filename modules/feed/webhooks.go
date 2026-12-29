package feed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net/netip"
	"strconv"
	"sync"
	"time"
	"uuid"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/zsrv/goscape/pkg/apiaccess"
	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/webhook"
)

// Webhooks are the feed sent to software instead of asked for. Each has its
// place in the feed, in the database, and gets what comes after it: some
// events at a time, in their order, and nothing new before the last delivery
// has arrived. So whatever happens at either end, it goes on where it was.
//
// An event is read from the feed right before every attempt, so that nobody is
// told of a player who has meanwhile been left out of it.

const (
	// batchMost is how many events one delivery has at most.
	batchMost = 100
	// sendingMost is how many requests are under way at once, and
	// sendingPerTeam how many of them are for one team's webhooks: servers
	// that answer slowly must not hold up everybody else's.
	sendingMost    = 100
	sendingPerTeam = 10
	// Of several processes one sends. It says so every sayEvery, and another
	// one takes over once it has not for sendsFor.
	sayEvery = 10 * time.Second
	sendsFor = 30 * time.Second
	// passedMost bounds what is remembered of webhooks there was nothing for.
	passedMost = 10_000
	// notedAfter is how often the place of a webhook is written down while
	// there is nothing for it.
	notedAfter = time.Minute
)

// waits are the times between one attempt at a delivery and the next. The last
// one stays.
var waits = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute, time.Hour}

// WebhooksConfig is about sending events to other people's software.
type WebhooksConfig struct {
	Enable bool `yaml:"enable"`

	// AllowNetworks names addresses, as CIDRs, that may be sent to although
	// they are not on the public internet, or are this machine's own.
	AllowNetworks []string `yaml:"allow_networks"`
}

func (c WebhooksConfig) allowed() (out []netip.Prefix, err error) {
	for _, s := range c.AllowNetworks {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("feed: webhooks.allow_networks: %w", err)
		}
		out = append(out, p)
	}
	return out, nil
}

// client is what reaches the other side: pkg/webhook's.
type client interface {
	Send(ctx context.Context, to webhook.Target, id string, body []byte) error
	Check(ctx context.Context, to webhook.Target, id string, body []byte) error
}

// sender sends the feed to the webhooks of both environments.
type sender struct {
	db     *gamedb.DB
	hubs   map[apiaccess.Environment]*hub
	client client
	log    *slog.Logger
	me     string
	count  metric.Int64Counter // nil when nothing is measured
	due    func(ctx context.Context, db *gamedb.DB, now time.Time) ([]apiaccess.Webhook, error)

	// Of run alone.
	sends time.Time // until when nobody else does
	said  time.Time

	wg sync.WaitGroup
	mu sync.Mutex
	// busy are the webhooks that are being sent to, and teams how many each
	// team has of them.
	busy  map[string]bool
	teams map[string]int
	// passed is how far there was nothing for a webhook.
	passed map[string]passed
}

type passed struct {
	from, to int64
	noted    time.Time // when it was last written down
}

func newSender(cfg Config, db *gamedb.DB, apis []*api, to client, log *slog.Logger) (*sender, error) {
	s := &sender{
		db: db, hubs: map[apiaccess.Environment]*hub{}, client: to, log: log, me: uuid.New().String(), due: apiaccess.Webhooks,
		busy: map[string]bool{}, teams: map[string]int{}, passed: map[string]passed{},
	}
	for _, a := range apis {
		s.hubs[a.env] = a.hub
	}
	if cfg.Meter != nil {
		var err error
		if s.count, err = cfg.Meter.Int64Counter("goscape.api.deliveries", metric.WithUnit("{delivery}"),
			metric.WithDescription("Deliveries to webhooks, by whether they arrived.")); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// run sends until ctx ends.
func (s *sender) run(ctx context.Context) {
	tick := time.Tick(pollEvery)
	for {
		select {
		case <-ctx.Done():
			s.wg.Wait()
			s.leave(context.WithoutCancel(ctx))
			return
		case <-tick:
			if s.mine(ctx) {
				s.look(ctx)
			}
		}
	}
}

// mine is whether this is the process that sends.
func (s *sender) mine(ctx context.Context) bool {
	now := time.Now()
	if now.Sub(s.said) < sayEvery {
		return now.Before(s.sends)
	}
	s.said = now
	ok, err := events.Take(ctx, s.db, s.me, now, now.Add(sendsFor))
	switch {
	case err != nil && ctx.Err() == nil:
		s.log.Warn("cannot find out who sends to the webhooks", slog.Any("err", err))
	case ok:
		// What is under way then is over before somebody else begins.
		s.sends = now.Add(sendsFor - webhook.Within)
	default:
		s.sends = time.Time{}
	}
	return now.Before(s.sends)
}

func (s *sender) leave(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := events.Leave(ctx, s.db, s.me, time.Now()); err != nil {
		s.log.Warn("the webhooks wait for half a minute until another process sends", slog.Any("err", err))
	}
}

// look begins whatever is due.
func (s *sender) look(ctx context.Context) {
	now := time.Now()
	// First what is under way: a delivery that ends while the database is
	// being read has moved its webhook on from what was read of it, which
	// would send the same events again.
	busy := s.underWay()
	due, err := s.due(ctx, s.db, now)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("the webhooks cannot be read; trying again in a second", slog.Any("err", err))
		}
		return
	}
	for _, w := range due {
		if busy[w.ID] {
			continue // until the next time, in a second
		}
		hub := s.hubs[w.Environment]
		if w.State == apiaccess.WebhookOn && w.Environment == apiaccess.Test && now.Sub(w.OnSince) >= apiaccess.TestWebhookFor {
			s.off(ctx, w, apiaccess.OffDay)
			continue
		}
		if w.State == apiaccess.WebhookOn && s.place(w) == hub.now().upTo {
			continue // it has everything
		}
		if !s.begin(w) {
			continue
		}
		s.wg.Go(func() {
			defer s.end(w)
			if w.State == apiaccess.WebhookChecking {
				s.check(ctx, w, hub)
				return
			}
			s.deliver(ctx, w, hub.src)
		})
	}
}

func (s *sender) underWay() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.busy)
}

// begin is whether there is room to send to w now, and takes it.
func (s *sender) begin(w apiaccess.Webhook) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[w.ID] || len(s.busy) >= sendingMost || s.teams[w.Team] >= sendingPerTeam {
		return false
	}
	s.busy[w.ID] = true
	s.teams[w.Team]++
	return true
}

func (s *sender) end(w apiaccess.Webhook) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, w.ID)
	if s.teams[w.Team]--; s.teams[w.Team] == 0 {
		delete(s.teams, w.Team)
	}
}

// place is how far w has got: further than the database says where there was
// nothing for it.
func (s *sender) place(w apiaccess.Webhook) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.passed[w.ID]; ok && p.from == w.SentTo {
		return p.to
	}
	return w.SentTo
}

// pass notes that there was nothing for w up to there. While that goes on it
// is written down now and then, which is soon enough: whoever goes on from
// an earlier place finds nothing again.
func (s *sender) pass(ctx context.Context, w apiaccess.Webhook, to int64) {
	now := time.Now()
	s.mu.Lock()
	if len(s.passed) > passedMost {
		clear(s.passed) // most are of webhooks that are gone
	}
	p, ok := s.passed[w.ID]
	if !ok || p.from != w.SentTo {
		p = passed{from: w.SentTo}
	}
	p.to = to
	due := now.Sub(p.noted) >= notedAfter || w.BatchTo != 0
	if due {
		p.from, p.noted = to, now
	}
	s.passed[w.ID] = p
	s.mu.Unlock()
	if due {
		s.note(ctx, w, apiaccess.WebhookPassed(ctx, s.db, w, to))
	}
}

// note logs what could not be written down. The webhook then goes on from
// where the database says, which sends something twice.
func (s *sender) note(ctx context.Context, w apiaccess.Webhook, err error) {
	if err != nil && ctx.Err() == nil {
		s.log.Error("not noted how far a webhook has got", slog.String("webhook", w.ID), slog.Any("err", err))
	}
}

func (s *sender) off(ctx context.Context, w apiaccess.Webhook, why apiaccess.WebhookOffWhy) {
	s.log.Info("webhook turned off", slog.String("webhook", w.ID), slog.String("why", string(why)))
	s.note(ctx, w, apiaccess.WebhookOver(ctx, s.db, w, why))
}

// delivery is what a request has in it: part of the feed, as the list has it.
type delivery struct {
	Events     []events.Event `json:"events"`
	NextCursor string         `json:"nextCursor"`
}

func encode(list []events.Event, to int64) ([]byte, error) {
	return json.Marshal(delivery{Events: append([]events.Event{}, list...), NextCursor: strconv.FormatInt(to, 10)})
}

func target(w apiaccess.Webhook) webhook.Target {
	return webhook.Target{URL: w.URL, Secrets: w.Secrets}
}

// check finds out whether an address may be sent to. What it asks with is an
// empty delivery, for software that takes it for one.
func (s *sender) check(ctx context.Context, w apiaccess.Webhook, h *hub) {
	last := h.now().upTo
	body, err := encode(nil, last)
	if err == nil {
		err = s.client.Check(ctx, target(w), w.ID+"-check-"+strconv.FormatInt(time.Now().Unix(), 10), body)
	}
	problem := ""
	if err != nil {
		var known bool
		if problem, known = s.problem(ctx, w, err); !known {
			return
		}
	}
	s.note(ctx, w, apiaccess.WebhookChecked(ctx, s.db, w, time.Now(), last, problem))
}

// problem is what to tell the team about an error. It is not known what
// became of a request when this end is stopping, and when the error is one of
// ours; it is logged then.
func (s *sender) problem(ctx context.Context, w apiaccess.Webhook, err error) (text string, known bool) {
	if f, ok := errors.AsType[*webhook.Failure](err); ok {
		s.log.Debug("webhook not reached", slog.String("webhook", w.ID), slog.Any("err", err))
		return f.Text, true
	}
	if ctx.Err() == nil {
		s.log.Error("webhook not sent to", slog.String("webhook", w.ID), slog.Any("err", err))
	}
	return "", false
}

// deliver sends w what comes next, if there is something.
func (s *sender) deliver(ctx context.Context, w apiaccess.Webhook, src source) {
	from := s.place(w)
	list, to, err := s.next(ctx, w, src, from)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("the event feed cannot be read for a webhook; trying again", slog.String("webhook", w.ID), slog.Any("err", err))
		}
		return
	}
	if len(list) == 0 {
		if to != from {
			s.pass(ctx, w, to)
		}
		return
	}
	body, err := encode(list, to)
	if err == nil {
		// What is in it is in its name, so another attempt has the same one.
		err = s.client.Send(ctx, target(w), fmt.Sprintf("%s-%d-%d", w.ID, from, to), body)
	}
	now := time.Now()
	if err == nil {
		s.measure(ctx, w, "delivered")
		s.note(ctx, w, apiaccess.WebhookDelivered(ctx, s.db, w, now, to))
		return
	}
	text, known := s.problem(ctx, w, err)
	if !known {
		s.cutOff(ctx, w, from, to)
		return
	}
	s.measure(ctx, w, "failed")
	f, _ := errors.AsType[*webhook.Failure](err)
	s.note(ctx, w, apiaccess.WebhookFailed(ctx, s.db, w, now, from, to, text, now.Add(wait(w.Tries, f.RetryAfter))))
	switch {
	case f.Gone:
		s.off(ctx, w, apiaccess.OffGone)
	case !w.FailingSince.IsZero() && now.Sub(w.FailingSince) >= apiaccess.WebhookGivesUp:
		s.off(ctx, w, apiaccess.OffFailing)
	}
}

// next is what w gets next, and up to where that is.
func (s *sender) next(ctx context.Context, w apiaccess.Webhook, src source, from int64) (list []events.Event, to int64, err error) {
	f := events.Filter{Types: w.Types}
	p, err := src.read(ctx, from, f, batchMost)
	switch {
	case errors.Is(err, events.ErrGone):
		// It was off, or its app without access, for so long that some of
		// what came after its place is no longer kept.
		p, err = src.read(ctx, events.FromStart, f, batchMost)
	case errors.Is(err, events.ErrAhead):
		// The database is another one than it was.
		to, err = src.last(ctx)
		return nil, to, err
	}
	if err != nil {
		return nil, 0, err
	}
	if w.BatchTo <= from || w.BatchTo >= p.Next {
		return p.Events, p.Next, nil
	}
	// The same as the last time, without what has come since.
	for _, e := range p.Events {
		if e.Seq <= w.BatchTo {
			list = append(list, e)
		}
	}
	return list, w.BatchTo, nil
}

// cutOff notes what was being sent when this process was told to stop.
func (s *sender) cutOff(ctx context.Context, w apiaccess.Webhook, from, to int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	s.note(ctx, w, apiaccess.WebhookCutOff(ctx, s.db, w, from, to))
}

// wait is how long to wait after so many attempts that failed before the last
// one: at least as long as the other side asks for, if that is not longer
// than it would be in the end anyway.
func wait(tries int, asked time.Duration) time.Duration {
	longest := waits[len(waits)-1]
	d := max(waits[min(tries, len(waits)-1)], min(asked, longest))
	// Not all at the same time, when they have failed at the same time.
	return d + rand.N(d/10)
}

func (s *sender) measure(ctx context.Context, w apiaccess.Webhook, result string) {
	if s.count != nil {
		s.count.Add(ctx, 1, metric.WithAttributes(attribute.String("goscape.api.name", "feed"),
			attribute.String("goscape.api.environment", string(w.Environment)), attribute.String("goscape.api.result", result)))
	}
}
