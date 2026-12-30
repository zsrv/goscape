package feed

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/problem"
)

// live is a world whose streams are served over a network in memory, in made
// up time: a minute passes at once when nobody has anything to do.
type live struct {
	*world
	srv *httptest.Server
}

func newLive(t *testing.T, edit func(*Config)) *live {
	t.Helper()
	// The test environment has had no events before this year.
	time.Sleep(time.Until(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)))
	db, _ := memoryDB(t)
	l := &live{world: newWorld(t, db, edit)}
	l.srv = httptest.NewTestServer(t, l.mux)
	// As the module's server has them, by which no stream must be held.
	l.srv.Config.ReadTimeout, l.srv.Config.WriteTimeout = 30*time.Second, 30*time.Second
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	for _, a := range l.apis {
		wg.Go(func() { a.hub.run(ctx) })
	}
	t.Cleanup(func() {
		for _, a := range l.apis {
			a.hub.close()
		}
		cancel()
		wg.Wait()
	})
	return l
}

// look waits until the hub has looked at the feed again, and is done with it:
// the test and the hub wake at the same moment, in no order.
func (l *live) look() {
	time.Sleep(pollEvery)
	synctest.Wait()
}

// message is one of a stream, as a library reads it.
type message struct{ id, event, data string }

// listener reads a stream as the standard says.
type listener struct {
	t      *testing.T
	status int
	header http.Header
	body   io.ReadCloser
	got    chan message // closed at the end

	mu sync.Mutex
	at place
}

// place is what a listener knows besides the messages.
type place struct {
	id    string // the last one, which a library would send back
	retry string
	beats int
}

func (s *listener) place() place {
	synctest.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.at
}

func (s *listener) note(f func(*place)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.at)
}

func (l *live) listen(target, token, lastID string) *listener {
	l.t.Helper()
	r, _ := http.NewRequestWithContext(l.t.Context(), http.MethodGet, "http://feed.example"+target, nil)
	r.Header.Set("Authorization", "Bearer "+token)
	if lastID != "" {
		r.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := l.srv.Client().Do(r)
	if err != nil {
		l.t.Fatal(err)
	}
	s := &listener{t: l.t, status: resp.StatusCode, header: resp.Header, body: resp.Body, got: make(chan message, 100_000)}
	l.t.Cleanup(func() { resp.Body.Close() })
	if s.status == http.StatusOK {
		go s.read()
	}
	return s
}

func (s *listener) read() {
	defer close(s.got)
	var m message
	for lines := bufio.NewScanner(s.body); lines.Scan(); {
		field, value, _ := strings.Cut(lines.Text(), ":")
		value = strings.TrimPrefix(value, " ")
		switch {
		case lines.Text() == "":
			if m.id != "" {
				s.note(func(p *place) { p.id = m.id })
			}
			if m.data != "" {
				s.got <- m
			}
			m = message{}
		case field == "":
			s.note(func(p *place) { p.beats++ })
		case field == "id":
			m.id = value
		case field == "event":
			m.event = value
		case field == "data":
			m.data += value
		case field == "retry":
			s.note(func(p *place) { p.retry = value })
		default:
			s.t.Errorf("a line that is not of a stream: %q", lines.Text())
		}
	}
}

// told is the events that have come by now, as short has them; "end" and its
// code when the server ended it, "." when it is over.
func (s *listener) told() string {
	s.t.Helper()
	synctest.Wait()
	var out string
	for {
		select {
		case m, ok := <-s.got:
			if !ok {
				return out + "."
			}
			if m.event == "end" {
				var p problem.Details
				if err := json.Unmarshal([]byte(m.data), &p); err != nil {
					s.t.Errorf("%s: %v", m.data, err)
				}
				out += "end " + p.Code
				continue
			}
			var e events.Event
			if err := json.Unmarshal([]byte(m.data), &e); err != nil || e.ID != m.id || m.event != "" {
				s.t.Errorf("%+v: %v", m, err)
			}
			out += short([]events.Event{e})
		default:
			return out
		}
	}
}

func (s *listener) want(want string) {
	s.t.Helper()
	if got := s.told(); got != want {
		s.t.Errorf("%q, want %q", got, want)
	}
}

func TestStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		tok := l.tokens[apiaccess.Production]
		l.up(1, 20)
		l.look()
		s := l.listen("/v1/events/stream", tok, "")
		h := s.header
		if s.status != 200 || h.Get("Content-Type") != "text/event-stream" || h.Get("Cache-Control") != "no-store" || h.Get("X-Accel-Buffering") != "no" {
			t.Fatalf("%d %v", s.status, h)
		}
		s.want("") // what was before it is not told
		if n, err := strconv.Atoi(s.place().retry); err != nil || n < 3000 || n > 7000 || s.place().id != "1" {
			t.Errorf("%+v", s.place())
		}
		l.up(1, 21)
		l.up(2, 22)
		l.look()
		s.want("Zezima=21 Durial321=22 ")
		if s.place().id != "3" {
			t.Errorf("id %q", s.place().id)
		}
		// Longer than the server lets an ordinary request take.
		time.Sleep(10 * time.Minute)
		l.up(1, 23)
		l.look()
		s.want("Zezima=23 ")
		if n := s.place().beats; n < 39 || n > 42 {
			t.Errorf("%d signs of life in ten minutes", n)
		}
	})
}

func TestStream_GoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		tok := l.tokens[apiaccess.Production]
		for i := range 4 {
			l.up(int64(i%2+1), 20+i)
		}
		l.look()
		for name, c := range map[string]struct{ target, id, want string }{
			"the header":               {"", "2", "Zezima=22 Durial321=23 "},
			"the address":              {"?cursor=1", "", "Durial321=21 Zezima=22 Durial321=23 "},
			"the header is later":      {"?cursor=1", "3", "Durial321=23 "},
			"from the very beginning":  {"?cursor=0", "", "Zezima=20 Durial321=21 Zezima=22 Durial321=23 "},
			"some only":                {"?cursor=0&player=" + durial, "", "Durial321=21 Durial321=23 "},
			"none of them":             {"?cursor=0&type=PlayerDeleted", "", ""},
			"up to date":               {"", "4", ""},
			"nothing said, some only":  {"?player=" + durial, "", ""},
			"nothing said, and a type": {"?type=LevelUp", "", ""},
		} {
			s := l.listen("/v1/events/stream"+c.target, tok, c.id)
			s.want(c.want)
			if s.place().id != "4" {
				t.Errorf("%s: it goes on from %q", name, s.place().id)
			}
			_ = s.body.Close()
			synctest.Wait()
		}
		if r := l.do(func() *http.Request {
			r := request("/v1/events/stream", tok)
			r.Header.Set("Last-Event-ID", "x")
			return r
		}()); r.Code != 400 || !strings.Contains(r.Body.String(), "Last-Event-ID must be") {
			t.Errorf("a header that is no place: %d %s", r.Code, r.Body)
		}
	})
}

// A stream that asked for some events gets those, and its place moves on with
// the others: it has not to look through them again when it comes back.
func TestStream_SomeOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		s := l.listen("/v1/events/stream?type=LevelUp&player="+durial, l.tokens[apiaccess.Production], "")
		s.want("")
		l.up(1, 20)
		l.up(2, 21)
		l.look()
		s.want("Durial321=21 ")
		for i := range 5 {
			l.up(1, 22+i)
		}
		l.look()
		s.want("")
		if at := s.place().id; at != "2" {
			t.Errorf("at %s before the next sign of life", at)
		}
		time.Sleep(beatEvery)
		s.want("")
		if at := s.place().id; at != "7" {
			t.Errorf("at %s after it, want 7", at)
		}
	})
}

// However much comes at once, it does not wait for the next look.
func TestStream_MuchAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		s := l.listen("/v1/events/stream", l.tokens[apiaccess.Production], "")
		s.want("")
		for range hubPage + 10 {
			l.up(1, 20)
		}
		l.look()
		if n := len(strings.Fields(s.told())); n != hubPage+10 {
			t.Errorf("%d events, want %d", n, hubPage+10)
		}
	})
}

// What is written while a stream catches up is told once, and in order.
func TestStream_NothingIsMissedOrTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		a := l.apis[apiaccess.Production]
		// More than a page of the past, and more in between.
		for i := range 2*maxLimit + 10 {
			l.up(1, 20+i%70)
		}
		l.look()
		slow := &between{source: a.src, at: 2, do: func() {
			for i := range 5 {
				l.up(2, 30+i)
			}
			a.hub.look(t.Context())
			for i := range 5 {
				l.up(2, 40+i)
			}
		}}
		a.src = slow
		s := l.listen("/v1/events/stream?cursor=0", l.tokens[apiaccess.Production], "")
		time.Sleep(3 * pollEvery)
		got := strings.Fields(s.told())
		if len(got) != 2*maxLimit+20 {
			t.Errorf("%d events, want %d", len(got), 2*maxLimit+20)
		}
		if end := strings.Join(got[len(got)-10:], " "); end != "Durial321=30 Durial321=31 Durial321=32 Durial321=33 Durial321=34 Durial321=40 Durial321=41 Durial321=42 Durial321=43 Durial321=44" {
			t.Error(end)
		}
		if s.place().id != strconv.Itoa(2*maxLimit+20) || slow.reads < 3 {
			t.Errorf("id %s after %d pages", s.place().id, slow.reads)
		}
	})
}

// between does something before one of its reads.
type between struct {
	source
	reads, at int
	do        func()
	err       error
}

func (b *between) read(ctx context.Context, after int64, f events.Filter, limit int) (events.Page, error) {
	if b.reads++; b.reads == b.at {
		b.do()
		if b.err != nil {
			return events.Page{}, b.err
		}
	}
	return b.source.read(ctx, after, f, limit)
}

// A stream does not outlive the right to it.
func TestStream_AccessEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		tok := l.tokens[apiaccess.Production]
		// A token is looked at every ten seconds, and the answer is as old as
		// that at most.
		const soon = 2*checkEvery + time.Second

		s := l.listen("/v1/events/stream", tok, "")
		s.want("")
		l.exec(`UPDATE developer_app SET paused_at = ?`, time.Now().UTC())
		time.Sleep(soon)
		s.want("end AppPaused.")
		l.exec(`UPDATE developer_app SET paused_at = NULL`)
		time.Sleep(soon)

		s = l.listen("/v1/events/stream", tok, "")
		l.exec(`DELETE FROM developer_grant`)
		time.Sleep(soon)
		s.want("end PermissionMissing.")
		l.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, granted_at) VALUES (1, ?, 1000, ?)`, apiaccess.FeedRead, time.Now().UTC())

		// A token lasts for an hour. This one has a minute left.
		old, err := apiaccess.Issue(t.Context(), l.db, time.Now().Add(time.Minute-apiaccess.TokenTTL), "production", "production", "")
		if err != nil {
			t.Fatal(err)
		}
		s = l.listen("/v1/events/stream", old.Raw, "")
		time.Sleep(50 * time.Second)
		s.want("")
		time.Sleep(soon)
		s.want("end InvalidToken.")

		// And its secret can be taken back before.
		s = l.listen("/v1/events/stream", l.token(apiaccess.Production), "")
		l.exec(`DELETE FROM developer_secret WHERE client_id = 'production'`)
		time.Sleep(soon)
		s.want("end InvalidToken.")
	})
}

func TestStream_HowMany(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, func(c *Config) { c.StreamsPerApp, c.MaxStreams = 2, 3 })
		refused := func(target, token string, status int, want string) {
			t.Helper()
			r := l.do(request(target, token))
			if r.Code != status || code(t, r) != want || r.Header().Get("Retry-After") != "30" {
				t.Errorf("%s: %d %s %v", target, r.Code, r.Body, r.Header())
			}
		}
		prod, test := l.tokens[apiaccess.Production], l.tokens[apiaccess.Test]
		one := l.listen("/v1/events/stream", prod, "")
		two := l.listen("/v1/events/stream", prod, "")
		refused("/v1/events/stream", prod, 429, codeTooManyStreams)
		// The environments do not take room from each other...
		three := l.listen("/test/v1/events/stream", test, "")
		// ...but this server has no more.
		refused("/test/v1/events/stream", test, 503, codeServerFull)
		if r := l.get("/v1/events"); r.Code != 200 {
			t.Errorf("the list: %d", r.Code)
		}
		for _, s := range []*listener{one, two, three} {
			if s.status != 200 {
				t.Errorf("%d", s.status)
			}
		}
		one.body.Close()
		synctest.Wait()
		again := l.listen("/v1/events/stream", prod, "")
		if again.status != 200 {
			t.Errorf("in the room of one that is over: %d", again.status)
		}
		// Asking what there would be takes none.
		two.body.Close()
		synctest.Wait()
		for range 3 {
			r := request("/v1/events/stream", prod)
			r.Method = http.MethodHead
			if rec := l.do(r); rec.Code != 200 || rec.Body.Len() != 0 || rec.Header().Get("Content-Type") != "text/event-stream" {
				t.Errorf("HEAD: %d %v %s", rec.Code, rec.Header(), rec.Body)
			}
		}
		if s := l.apis[apiaccess.Production].streams; s.open != 2 || len(s.byApp) != 2 {
			t.Errorf("%d open, %v", s.open, s.byApp)
		}
	})
}

// Streams end when the server is to stop; it would wait for them otherwise.
func TestStream_ServerStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		s := l.listen("/v1/events/stream", l.tokens[apiaccess.Production], "")
		s.want("")
		l.apis[apiaccess.Production].hub.close()
		s.want(".")
	})
}

// Whoever does not read is not waited for.
func TestStream_DoesNotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		// Unlike the network of httptest, a pipe takes nothing that is not read.
		here, there := net.Pipe()
		defer here.Close()
		srv := &http.Server{Handler: l.mux, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
		lis := &single{conn: there, closed: make(chan struct{})}
		go srv.Serve(lis)
		defer func() { _ = srv.Close() }()
		if err := request("/v1/events/stream", l.tokens[apiaccess.Production]).Write(here); err != nil {
			t.Fatal(err)
		}
		in := bufio.NewReader(here)
		if line, err := in.ReadString('\n'); err != nil || line != "HTTP/1.1 200 OK\r\n" {
			t.Fatalf("%q %v", line, err)
		}
		open := func() int {
			synctest.Wait()
			s := l.apis[apiaccess.Production].streams
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.open
		}
		time.Sleep(beatEvery + writeWithin - time.Second)
		if open() != 1 {
			t.Error("it was given up at once")
		}
		time.Sleep(2 * time.Second)
		if open() != 0 {
			t.Error("it is still waited for")
		}
	})
}

// single is a listener that one connection comes in at.
type single struct {
	conn   net.Conn
	once   sync.Once
	closed chan struct{}
}

func (s *single) Accept() (net.Conn, error) {
	if c := s.conn; c != nil {
		s.conn = nil
		return c, nil
	}
	<-s.closed
	return nil, net.ErrClosed
}
func (s *single) Close() error   { s.once.Do(func() { close(s.closed) }); return nil }
func (s *single) Addr() net.Addr { return &net.TCPAddr{} }

// One that is too far behind is ended, and can come back for the rest.
func TestStream_TooFarBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		a := l.apis[apiaccess.Production]
		s := l.listen("/v1/events/stream", l.tokens[apiaccess.Production], "")
		s.want("")
		// As if all this had come while it was sending.
		at := a.hub.now()
		e := events.Event{Type: events.TypePlayerDeleted}
		first := &node{events: []events.Event{e}, upTo: at.upTo + 1, more: make(chan struct{})}
		first.events[0].Seq, first.events[0].ID = first.upTo, "1"
		a.hub.mu.Lock()
		a.hub.newest = &node{upTo: at.upTo + 2 + maxBehind, more: make(chan struct{})}
		a.hub.mu.Unlock()
		at.next = first
		close(at.more)
		s.want(".")
	})
}

// A database that is away for a while is waited for.
func TestStream_DatabaseAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		a := l.apis[apiaccess.Production]
		s := l.listen("/v1/events/stream", l.tokens[apiaccess.Production], "")
		s.want("")
		l.exec(`ALTER TABLE feed_state RENAME TO away`)
		l.exec(`ALTER TABLE developer_token RENAME TO away_too`)
		time.Sleep(time.Minute)
		s.want("")
		if r := l.get("/v1/events"); r.Code != 500 || code(t, r) != codeInternalError || strings.Contains(r.Body.String(), "feed_state") {
			t.Errorf("%d %s", r.Code, r.Body)
		}
		l.exec(`ALTER TABLE away RENAME TO feed_state`)
		l.exec(`ALTER TABLE away_too RENAME TO developer_token`)
		l.up(1, 20)
		l.look()
		s.want("Zezima=20 ")
		if a.hub.failed {
			t.Error("the hub does not know that it works again")
		}

		// One that comes back shorter than it was is another one.
		l.exec(`UPDATE feed_state SET last_seq = 0`)
		l.look()
		s.want(".")
		s = l.listen("/v1/events/stream", l.tokens[apiaccess.Production], "")
		s.want("")
		if s.place().id != "0" {
			t.Errorf("it goes on from %q", s.place().id)
		}
	})
}

// When the events before it cannot be read any more it ends, and does not go
// on as if there had been none.
func TestStream_CatchingUpFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		for i := range maxLimit + 10 {
			l.up(1, 20+i%70)
		}
		l.look()
		a := l.apis[apiaccess.Production]
		a.src = &between{source: a.src, at: 2, do: func() {}, err: errors.New("away")}
		s := l.listen("/v1/events/stream?cursor=0", l.tokens[apiaccess.Production], "")
		got := s.told()
		if n := len(strings.Fields(got)); n != maxLimit+1 || !strings.HasSuffix(got, ".") {
			t.Errorf("%d events, %s", n, got[len(got)-20:])
		}
		if s.place().id != strconv.Itoa(maxLimit) {
			t.Errorf("it goes on from %s", s.place().id)
		}
	})
}

// The test environment's stream, as somebody trying it out sees it.
func TestStream_MadeUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		s := l.listen("/test/v1/events/stream", l.tokens[apiaccess.Test], "")
		time.Sleep(5*time.Minute + time.Second)
		got := s.told()
		if n := len(strings.Fields(strings.NewReplacer("r ", "r", "Renamed ", "Renamed").Replace(got))); n != 60 || strings.Count(got, "Leaver") != 1 || strings.Count(got, "Renamed") != 1 || strings.Count(got, "- ") != 1 {
			t.Errorf("%d in five minutes: %s", n, got)
		}
		missed := s.place().id
		s.body.Close()
		time.Sleep(time.Minute)
		s = l.listen("/test/v1/events/stream", l.tokens[apiaccess.Test], missed)
		if got := s.told(); strings.Count(got, "=")+strings.Count(got, "- ") != 12 {
			t.Errorf("after a minute away: %s", got)
		}
	})
}
