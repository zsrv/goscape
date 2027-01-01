package account

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
	"uuid"
)

// Mailer sends the portal's mail (verification, password reset, notices) until
// ctx ends. logMailer is the fallback for a portal without smtp.host, which
// still works that way: links are visible in the server's log.
type Mailer interface {
	Send(ctx context.Context, to, subject, body string) error
}

type logMailer struct{ log *slog.Logger }

func newLogMailer(log *slog.Logger) Mailer { return &logMailer{log: log} }

func (m *logMailer) Send(_ context.Context, to, subject, body string) error {
	m.log.Info("outbound mail (smtp.host not configured — logging instead)",
		slog.String("to", to), slog.String("subject", subject), slog.String("body", body))
	return nil
}

// mailTimeout is how long one mail may take from the connection on.
const mailTimeout = 30 * time.Second

// How the connection to the mail server is encrypted (account.smtp.tls).
const (
	// SMTPTLSAuto is implicit TLS on port 465, and STARTTLS on any other
	// where the server offers it.
	SMTPTLSAuto = "auto"
	// SMTPTLSStart is STARTTLS, and no mail where the server does not offer it.
	SMTPTLSStart = "starttls"
	// SMTPTLSImplicit is TLS from the first byte on.
	SMTPTLSImplicit = "implicit"
)

const smtpsPort = 465

// validate reports what would keep every mail from going out.
func (c SMTPConfig) validate() error {
	if c.Host == "" {
		return nil
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("account: smtp.port must be in [1, 65535], got %d", c.Port)
	}
	if c.From == "" {
		return errors.New("account: smtp.from must be set with smtp.host: mail servers refuse mail from nobody")
	}
	from, err := mail.ParseAddress(c.From)
	if err != nil {
		return fmt.Errorf("account: smtp.from %q is not an email address, such as no-reply@example.com or Name <no-reply@example.com>: %w", c.From, err)
	}
	if !isASCII(from.Address) {
		return fmt.Errorf("account: smtp.from %q: the address itself must be ASCII", c.From)
	}
	switch c.TLS {
	case SMTPTLSAuto, SMTPTLSStart, SMTPTLSImplicit:
		return nil
	}
	return fmt.Errorf("account: smtp.tls must be %q, %q or %q, got %q", SMTPTLSAuto, SMTPTLSStart, SMTPTLSImplicit, c.TLS)
}

func isASCII(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r > '~' })
}

// buildMailMessage assembles a text/plain message (RFC 5322).
func buildMailMessage(from *mail.Address, to, subject, body string, now time.Time) []byte {
	var b bytes.Buffer
	_, domain, _ := strings.Cut(from.Address, "@")
	for _, h := range [][2]string{
		{"Date", now.Format(time.RFC1123Z)},
		{"From", from.String()},
		{"To", (&mail.Address{Address: to}).String()},
		{"Subject", mime.QEncoding.Encode("utf-8", subject)},
		{"Message-ID", "<" + uuid.New().String() + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
		{"Auto-Submitted", "auto-generated"}, // no holiday replies (RFC 3834)
	} {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	w := quotedprintable.NewWriter(&b)
	_, _ = w.Write([]byte(body))
	_ = w.Close()
	return b.Bytes()
}

// smtpMailer sends through a single relay.
type smtpMailer struct {
	cfg  SMTPConfig
	from *mail.Address
	// roots is who may vouch for the server's certificate; nil is whom the
	// system trusts.
	roots *x509.CertPool
}

// newSMTPMailer is for a config that validate has passed.
func newSMTPMailer(cfg SMTPConfig) (Mailer, error) {
	from, err := mail.ParseAddress(cfg.From)
	if err != nil {
		return nil, fmt.Errorf("account: smtp.from: %w", err)
	}
	return &smtpMailer{cfg: cfg, from: from}, nil
}

func (m *smtpMailer) tls() *tls.Config {
	return &tls.Config{ServerName: m.cfg.Host, RootCAs: m.roots}
}

// Send hands one mail to the relay. A relay that accepts the connection and
// says nothing does not hold it up for longer than ctx and mailTimeout allow.
func (m *smtpMailer) Send(ctx context.Context, to, subject, body string) error {
	ctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(m.cfg.Host, strconv.Itoa(m.cfg.Port)))
	if err != nil {
		return fmt.Errorf("account: mail server: %w", err)
	}
	defer conn.Close()
	if end, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(end)
	}
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	if m.cfg.TLS == SMTPTLSImplicit || m.cfg.TLS == SMTPTLSAuto && m.cfg.Port == smtpsPort {
		secure := tls.Client(conn, m.tls())
		if err := secure.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("account: mail server: %w", err)
		}
		conn = secure
	}
	if err := m.talk(conn, to, buildMailMessage(m.from, to, subject, body, time.Now())); err != nil {
		return fmt.Errorf("account: mail server: %w", err)
	}
	return nil
}

func (m *smtpMailer) talk(conn net.Conn, to string, message []byte) error {
	c, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		return err
	}
	// The name that goes with the sender, and not this machine's, which is
	// nobody's business.
	_, domain, _ := strings.Cut(m.from.Address, "@")
	if err := c.Hello(domain); err != nil {
		return err
	}
	if _, encrypted := c.TLSConnectionState(); !encrypted {
		if offered, _ := c.Extension("STARTTLS"); offered {
			if err := c.StartTLS(m.tls()); err != nil {
				return err
			}
		} else if m.cfg.TLS == SMTPTLSStart {
			return errors.New("it does not offer STARTTLS, which smtp.tls asks for")
		}
	}
	if m.cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, m.cfg.Host)); err != nil {
			return err
		}
	}
	if err := c.Mail(m.from.Address); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(message); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	_ = c.Quit() // the mail has been taken already
	return nil
}

// mailRefused reports whether the mail server said for good that it does not
// take a mail, so that trying again is of no use. Anything else (no answer, no
// connection, "later") concerns the next mail as much as this one.
func mailRefused(err error) bool {
	reply, ok := errors.AsType[*textproto.Error](err)
	return ok && reply.Code >= 500
}
