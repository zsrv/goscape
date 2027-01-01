package account

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/dskit/services"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/util/testport"
)

func TestBuildMailMessage(t *testing.T) {
	now := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	link := "https://accounts.example.com/verify-email?token=" + strings.Repeat("a1", 32)
	body := "Öffne this:\r\n\r\n" + link + "\r\n\r\nGood bye.\r\n"
	from := &mail.Address{Name: "Göscape", Address: "no-reply@example.com"}
	raw := buildMailMessage(from, "player@example.org", "Prüfe your account", body, now)
	if !bytes.HasPrefix(raw, []byte("Date: Sat, 02 Jan 2027 03:04:05 +0000\r\nFrom: ")) {
		t.Errorf("begins with %q", raw[:60])
	}
	for line := range bytes.SplitSeq(raw, []byte("\r\n")) {
		if len(line) > 78 || bytes.ContainsFunc(line, func(r rune) bool { return r > '~' || r == '\n' || r == '\r' }) {
			t.Errorf("not a line for a mail server: %q", line)
		}
	}
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Header.Date(); err != nil || !got.Equal(now) {
		t.Errorf("date %v, %v", got, err)
	}
	for h, want := range map[string]string{"From": `Göscape <no-reply@example.com>`, "To": "<player@example.org>"} {
		a, err := m.Header.AddressList(h)
		w, _ := mail.ParseAddress(want)
		if err != nil || len(a) != 1 || *a[0] != *w {
			t.Errorf("%s: %v, %v", h, a, err)
		}
	}
	if id := m.Header.Get("Message-Id"); !strings.HasSuffix(id, "@example.com>") || len(id) < 40 ||
		bytes.Contains(buildMailMessage(from, "x@example.org", "s", body, now), []byte(id)) {
		t.Errorf("Message-ID %q", id)
	}
	read, err := io.ReadAll(quotedprintable.NewReader(m.Body))
	if err != nil || string(read) != body {
		t.Errorf("the text is %q, %v", read, err)
	}
}

func TestSMTPConfig_Validate(t *testing.T) {
	good := SMTPConfig{Host: "mail.example.com", Port: 587, From: "no-reply@example.com", TLS: SMTPTLSAuto}
	for _, c := range []struct {
		name string
		edit func(*SMTPConfig)
		want string // "" for a config that is accepted
	}{
		{"an address", func(*SMTPConfig) {}, ""},
		{"a name too", func(c *SMTPConfig) { c.From = "Göscape <no-reply@example.com>" }, ""},
		{"no mail at all", func(c *SMTPConfig) { *c = SMTPConfig{} }, ""},
		{"from nobody", func(c *SMTPConfig) { c.From = "" }, "smtp.from"},
		{"not an address", func(c *SMTPConfig) { c.From = "Goscape" }, "smtp.from"},
		{"an address beyond ASCII", func(c *SMTPConfig) { c.From = "ö@example.com" }, "smtp.from"},
		{"no port", func(c *SMTPConfig) { c.Port = 0 }, "smtp.port"},
		{"tls", func(c *SMTPConfig) { c.TLS = "yes" }, "smtp.tls"},
	} {
		cfg := defaultConfig(t)
		cfg.Enable, cfg.PublicURL, cfg.SMTP = true, "http://portal.test", good
		c.edit(&cfg.SMTP)
		err := cfg.Validate()
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// relay is a mail server that takes what it is given.
type relay struct {
	t        *testing.T
	lis      net.Listener
	tls      *tls.Config
	starttls bool   // it offers STARTTLS
	refuses  string // what it says to RCPT, "" when it takes the mail
	got      chan string
}

func newRelay(t *testing.T, implicit bool, edit func(*relay)) (*relay, *smtpMailer) {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.StartTLS() // for its certificate, which is for example.com and 127.0.0.1
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	r := &relay{t: t, tls: &tls.Config{Certificates: srv.TLS.Certificates}, got: make(chan string, 64)}
	edit(r)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := lis.Addr().(*net.TCPAddr).Port
	if implicit {
		lis = tls.NewListener(lis, r.tls)
	}
	r.lis = lis
	t.Cleanup(func() { lis.Close() })
	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			go r.serve(conn)
		}
	}()
	m, err := newSMTPMailer(SMTPConfig{Host: "127.0.0.1", Port: port, From: "Goscape <no-reply@example.com>", TLS: SMTPTLSAuto})
	if err != nil {
		t.Fatal(err)
	}
	m.(*smtpMailer).roots = roots
	return r, m.(*smtpMailer)
}

// serve answers one connection, and writes down what it was told.
func (r *relay) serve(conn net.Conn) {
	defer conn.Close()
	in := bufio.NewReader(conn)
	say := func(s string) { fmt.Fprintf(conn, "%s\r\n", s) }
	_, encrypted := conn.(*tls.Conn)
	say("220 ready")
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		if verb, _, _ := strings.Cut(line, " "); verb != "DATA" && verb != "QUIT" {
			r.got <- line
		}
		switch {
		case strings.HasPrefix(line, "EHLO"):
			if r.starttls && !encrypted {
				say("250-hello")
				say("250 STARTTLS")
			} else {
				say("250-hello")
				say("250 AUTH PLAIN")
			}
		case line == "STARTTLS":
			say("220 go on")
			conn = tls.Server(conn, r.tls)
			in, encrypted = bufio.NewReader(conn), true
		case strings.HasPrefix(line, "RCPT") && r.refuses != "":
			say(r.refuses)
		case line == "DATA":
			say("354 go on")
			text, err := textproto.NewReader(in).ReadDotBytes()
			if err != nil {
				return
			}
			r.got <- string(text)
			say("250 taken")
		case line == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func TestSMTPMailer(t *testing.T) {
	plain := func(*relay) {}
	offers := func(r *relay) { r.starttls = true }
	for _, c := range []struct {
		name     string
		implicit bool // the server speaks TLS from the start
		relay    func(*relay)
		tls      string
		want     string // the conversation but for the mail, "" for none
	}{
		{"without encryption", false, plain, SMTPTLSAuto, "EHLO example.com|MAIL FROM:<no-reply@example.com>|RCPT TO:<player@example.org>"},
		{"STARTTLS when it is offered", false, offers, SMTPTLSAuto, "EHLO example.com|STARTTLS|EHLO example.com|MAIL FROM:<no-reply@example.com>|RCPT TO:<player@example.org>"},
		{"STARTTLS that is asked for", false, offers, SMTPTLSStart, "EHLO example.com|STARTTLS|EHLO example.com|MAIL FROM:<no-reply@example.com>|RCPT TO:<player@example.org>"},
		{"and not offered", false, plain, SMTPTLSStart, ""},
		{"TLS from the start", true, plain, SMTPTLSImplicit, "EHLO example.com|MAIL FROM:<no-reply@example.com>|RCPT TO:<player@example.org>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, m := newRelay(t, c.implicit, c.relay)
			m.cfg.TLS = c.tls
			err := m.Send(t.Context(), "player@example.org", "Hello", "Some text.\r\n")
			if c.want == "" {
				if err == nil {
					t.Error("the mail went out")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for want := range strings.SplitSeq(c.want, "|") {
				if got := <-r.got; !strings.HasPrefix(got, want) {
					t.Errorf("it was told %q, want %q", got, want)
				}
			}
			if got := <-r.got; !strings.Contains(got, "\n\nSome text.\n") || strings.HasPrefix(got, "\n") {
				t.Errorf("the mail is %q", got)
			}
		})
	}
	t.Run("a certificate that nobody vouches for", func(t *testing.T) {
		_, m := newRelay(t, true, plain)
		m.cfg.TLS, m.roots = SMTPTLSImplicit, nil
		if err := m.Send(t.Context(), "player@example.org", "Hello", "x"); err == nil {
			t.Error("the mail went out")
		}
	})
}

// A mail server that takes the connection and says nothing holds nothing up for
// longer than it may.
func TestSMTPMailer_SilentServer(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()
	for _, how := range []string{SMTPTLSAuto, SMTPTLSImplicit} {
		m, err := newSMTPMailer(SMTPConfig{Host: "127.0.0.1", Port: lis.Addr().(*net.TCPAddr).Port, From: "a@example.com", TLS: how})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(50*time.Millisecond, cancel)
		begun := time.Now()
		err = m.Send(ctx, "b@example.com", "s", "b")
		if took := time.Since(begun); err == nil || took > 5*time.Second {
			t.Errorf("%s: %v after %v", how, err, took)
		}
		if mailRefused(err) {
			t.Errorf("%s: no answer is taken for a no", how)
		}
	}
}

func TestMailRefused(t *testing.T) {
	for answer, want := range map[string]bool{"550 no such user": true, "450 later": false} {
		_, m := newRelay(t, false, func(r *relay) { r.refuses = answer })
		if err := m.Send(t.Context(), "b@example.com", "s", "b"); err == nil || mailRefused(err) != want {
			t.Errorf("%s: %v", answer, err)
		}
	}
}

// downMailer fails as it is told, and counts.
type downMailer struct {
	err   error
	tried int
}

func (m *downMailer) Send(context.Context, string, string, string) error {
	m.tried++
	return m.err
}

// While the mail server is away one reminder is tried and all of them are kept
// for the next round; one that is refused is not in the way of the others.
func TestRunDeletions_MailServerAway(t *testing.T) {
	p, s := newTestPortal(t)
	const n = 3
	now := time.Now().UTC()
	p.now = func() time.Time { return now }
	for i := range n {
		id := verifiedAccount(t, s, fmt.Sprintf("p%d@example.com", i))
		if err := s.RequestDeletion(t.Context(), id, now, now.Add(24*time.Hour), false); err != nil {
			t.Fatal(err)
		}
	}
	round := func(err error, want int) {
		t.Helper()
		m := &downMailer{err: err}
		p.mailer = m
		p.runDeletions(t.Context())
		if m.tried != want {
			t.Errorf("%v: %d tried, want %d", err, m.tried, want)
		}
	}
	round(errors.New("no answer"), 1)
	round(errors.New("no answer"), 1)
	round(fmt.Errorf("mail server: %w", &textproto.Error{Code: 550, Msg: "no such user"}), n)
	round(nil, 0)
}

// A portal without a mail server says so when it starts: its log then holds
// what logs people in.
func TestAccount_WarnsWithoutMail(t *testing.T) {
	dbCfg := gamedb.Config{Backend: gamedb.BackendSQLite, SQLite: gamedb.SQLiteConfig{DSN: filepath.Join(t.TempDir(), "test.db")}}
	db, err := gamedb.Open(dbCfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{"": true, "127.0.0.1": false} {
		var log bytes.Buffer
		cfg := defaultConfig(t)
		cfg.Enable, cfg.PublicURL = true, "http://portal.test"
		cfg.HTTPListenPort, cfg.GRPCListenPort = testport.Free(t), testport.Free(t)
		cfg.SMTP.Host, cfg.SMTP.From = host, "a@example.com"
		a, err := New(cfg, dbCfg, slog.New(slog.NewTextHandler(&log, nil)))
		if err != nil {
			t.Fatal(err)
		}
		if err := services.StartAndAwaitRunning(t.Context(), a); err != nil {
			t.Fatal(err)
		}
		if err := services.StopAndAwaitTerminated(t.Context(), a); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(log.String(), "account.smtp.host is not set"); got != want {
			t.Errorf("host %q: warned %v, want %v", host, got, want)
		}
	}
}
