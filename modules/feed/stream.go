package feed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/zsrv/goscape/pkg/apiaccess"
	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/problem"
)

// The live feed is Server-Sent Events (the WHATWG's HTML standard, section
// 9.2): an answer that does not end, in lines of text. Each event is sent with
// its id, and whoever is cut off sends the last one back in Last-Event-ID.

const (
	// beatEvery is how often something is sent when nothing happens, so that
	// neither side, nor a proxy between them, takes the silence for the end.
	// It says how far the feed has got: a stream with a filter would
	// otherwise go on from long ago after it was cut off.
	beatEvery = 15 * time.Second
	// checkEvery is how often a stream's token is looked at again.
	checkEvery = 10 * time.Second
	// writeWithin is how long the other side may take to accept a write.
	writeWithin = 30 * time.Second
	// tooManyWait is the advice to whoever cannot have a stream now.
	tooManyWait = 30 * time.Second
)

// streams counts the ones that are open, in both environments.
type streams struct {
	perApp, most int
	gauge        metric.Int64UpDownCounter // nil when nothing is measured

	mu    sync.Mutex
	open  int
	byApp map[string]int // by client ID, which an app has one of in each environment
}

func newStreams(cfg Config) (*streams, error) {
	s := &streams{perApp: cfg.StreamsPerApp, most: cfg.MaxStreams, byApp: map[string]int{}}
	if cfg.Meter != nil {
		var err error
		if s.gauge, err = cfg.Meter.Int64UpDownCounter("goscape.api.streams", metric.WithUnit("{stream}"),
			metric.WithDescription("Live streams of goscape's APIs that are open.")); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// add counts one more, or says why there cannot be. done is to be called when
// it is over.
func (s *streams) add(ctx context.Context, app *apiaccess.App) (done func(), refusal *apiaccess.Refusal) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.perApp > 0 && s.byApp[app.ClientID] >= s.perApp {
		return nil, &apiaccess.Refusal{Status: http.StatusTooManyRequests, Code: codeTooManyStreams, RetryAfter: tooManyWait,
			Detail: fmt.Sprintf("The app has %d streams open, which is as many as it may. Close one. One stream can carry everything there is.", s.perApp)}
	}
	if s.most > 0 && s.open >= s.most {
		return nil, &apiaccess.Refusal{Status: http.StatusServiceUnavailable, Code: codeServerFull, RetryAfter: tooManyWait,
			Detail: "This server has no room for another stream. Wait as many seconds as the Retry-After header says, or ask for /v1/events now and then."}
	}
	s.open++
	s.byApp[app.ClientID]++
	s.count(ctx, app, 1)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.open--
		if s.byApp[app.ClientID]--; s.byApp[app.ClientID] == 0 {
			delete(s.byApp, app.ClientID)
		}
		s.count(context.WithoutCancel(ctx), app, -1)
	}, nil
}

func (s *streams) count(ctx context.Context, app *apiaccess.App, n int64) {
	if s.gauge != nil {
		s.gauge.Add(ctx, n, metric.WithAttributes(attribute.String("goscape.api.name", "feed"), attribute.String("goscape.api.environment", string(app.Environment))))
	}
}

func (a *api) handleStream(w http.ResponseWriter, r *http.Request, c caller) {
	q, ok := a.query(w, r)
	if !ok {
		return
	}
	f, ok := a.filter(w, q)
	if !ok {
		return
	}
	// The header is from a client that was cut off and comes back, with the
	// address it first came with: it is the later of the two.
	name, from := "Last-Event-ID", r.Header.Get("Last-Event-ID")
	if from == "" {
		name, from = "cursor", q.Get("cursor")
	}
	// First where the stream goes on live, then what there is before it: so
	// nothing falls between the two.
	at := a.hub.now()
	after := at.upTo
	var p events.Page
	if from != "" {
		if after, ok = a.cursor(w, name, from); !ok {
			return
		}
		var err error
		if p, err = a.src.read(r.Context(), after, f, maxLimit); err != nil {
			a.notRead(w, err)
			return
		}
	}
	done, refusal := a.streams.add(r.Context(), c.App)
	if refusal != nil {
		a.refuse(w, refusal)
		return
	}
	defer done()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx, and those who learned from it
	h.Set("Connection", "close")     // its deadlines are not for another request
	if r.Method == http.MethodHead {
		return
	}
	rc := http.NewResponseController(w)
	// The server's own would end the stream: Go takes the time that a request
	// may take to be read for the time that the other side may be silent.
	if err := rc.SetReadDeadline(time.Time{}); err != nil {
		a.internal(w, "prepare stream", err)
		return
	}
	s := &stream{w: w, rc: rc, filter: f, after: after}
	// Not all of them at the same moment after a restart.
	s.line("retry: ", strconv.Itoa(3000+rand.IntN(4000)))
	for from != "" {
		s.events(p.Events)
		s.reach(p.Next)
		err := s.flush()
		if err != nil {
			a.log.Debug("stream ended", slog.String("app", c.ID), slog.String("why", err.Error()))
			return
		}
		if !p.More {
			break
		}
		if p, err = a.src.read(r.Context(), s.after, f, maxLimit); err != nil {
			a.log.Debug("stream ended: the events before it cannot be read", slog.Any("err", err))
			return
		}
	}
	s.beat() // where it is now, also when none of all that was asked for
	why := a.follow(r.Context(), s, at, c)
	a.log.Debug("stream ended", slog.String("app", c.ID), slog.String("why", why))
}

// follow sends what comes after at until the stream ends, and says why it
// did.
func (a *api) follow(ctx context.Context, s *stream, at *node, c caller) string {
	beat, check := time.NewTimer(beatEvery), time.NewTicker(checkEvery)
	defer beat.Stop()
	defer check.Stop()
	if err := s.flush(); err != nil {
		return err.Error()
	}
	for {
		select {
		case <-ctx.Done():
			return "the other side has gone"
		case <-a.hub.closed:
			return "the server stops"
		case <-at.more:
			if at = at.next; at == nil {
				return "the feed does not go on"
			}
			s.events(at.events)
			s.reach(at.upTo)
			if s.empty() {
				continue
			}
			if a.hub.now().upTo-at.upTo > maxBehind {
				return "it is too far behind"
			}
		case <-beat.C:
			s.beat()
		case <-check.C:
			err := a.gate.Still(ctx, c.token, a.env)
			refusal, ok := errors.AsType[*apiaccess.Refusal](err)
			if !ok {
				if err != nil {
					a.log.Debug("the app behind a stream was not looked up; going on", slog.Any("err", err))
				}
				continue
			}
			s.end(problem.New(refusal.Status, refusal.Code, refusal.Detail))
			_ = s.flush()
			return refusal.Code
		}
		if err := s.flush(); err != nil {
			return err.Error()
		}
		beat.Reset(beatEvery)
	}
}

// stream writes to one app.
type stream struct {
	w      http.ResponseWriter
	rc     *http.ResponseController
	filter events.Filter
	after  int64 // everything up to here is dealt with
	buf    bytes.Buffer
}

func (s *stream) line(field, value string) {
	s.buf.WriteString(field)
	s.buf.WriteString(value)
	s.buf.WriteByte('\n')
}

// events writes those that the app wants and does not have.
func (s *stream) events(list []events.Event) {
	for _, e := range list {
		if e.Seq <= s.after || !s.filter.Match(e) {
			continue
		}
		body, err := json.Marshal(e)
		if err != nil { // there is nothing in one that cannot be written
			continue
		}
		s.line("id: ", e.ID)
		s.line("data: ", string(body))
		s.line("", "")
	}
}

// reach notes that everything up to n is dealt with.
func (s *stream) reach(n int64) { s.after = max(s.after, n) }

// beat says how far the feed has got. Without data it is no message to
// whoever reads the stream, and only its id is kept.
func (s *stream) beat() {
	s.line(": ", "still here")
	s.line("id: ", strconv.FormatInt(s.after, 10))
	s.line("", "")
}

// end says why the server ends the stream. It has a name of its own, so that
// it is not taken for an event of the game.
func (s *stream) end(why problem.Details) {
	body, err := json.Marshal(why)
	if err != nil {
		return
	}
	s.line("event: ", "end")
	s.line("data: ", string(body))
	s.line("", "")
}

func (s *stream) empty() bool { return s.buf.Len() == 0 }

// flush sends what was written.
func (s *stream) flush() error {
	if s.empty() {
		return nil
	}
	if err := s.rc.SetWriteDeadline(time.Now().Add(writeWithin)); err != nil {
		return fmt.Errorf("set write deadline: %w", err)
	}
	if _, err := s.buf.WriteTo(s.w); err != nil {
		return err
	}
	return s.rc.Flush()
}
