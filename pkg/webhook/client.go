package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"syscall"
	"time"
)

const (
	// Within is how long a request may take in all.
	Within    = 15 * time.Second
	connectIn = 5 * time.Second
	// maxAnswer is how much of an answer's body is read. Nobody looks at it:
	// it is only so that the connection can be used again.
	maxAnswer  = 4 << 10
	maxHeaders = 16 << 10
)

// Target is where requests go, and what they are signed with.
type Target struct {
	URL     string
	Secrets []string // the newest first
}

// Failure is a request that did not do what it should have. Text is for the
// people who look after the address. It says nothing that could tell them
// about the operator's own network, and Error, which may, is for the log.
type Failure struct {
	Text string
	// Gone is whether the other side wants no more of it.
	Gone bool
	// RetryAfter is how long the other side asks to be left alone, 0 when it
	// does not say.
	RetryAfter time.Duration

	cause error
}

func (f *Failure) Error() string {
	if f.cause != nil {
		return "webhook: " + f.Text + " (" + f.cause.Error() + ")"
	}
	return "webhook: " + f.Text
}

func (f *Failure) Unwrap() error { return f.cause }

// Client sends requests. It follows no redirects and uses no proxy: both
// would have it connect to something it has not looked at.
type Client struct {
	http *http.Client
	now  func() time.Time
}

var errNotPublic = errors.New("not on the public internet")

// NewClient makes a client. allow names addresses that may be reached although
// they are not on the public internet, and roots whose certificates are
// trusted, nil for those that the system trusts.
func NewClient(allow []netip.Prefix, roots *x509.CertPool) *Client {
	dialer := &net.Dialer{
		Timeout: connectIn,
		// This is called with the address that the name turned out to have,
		// for every attempt to connect. A name that is looked up beforehand
		// can lead somewhere else the next moment.
		Control: func(_, address string, _ syscall.RawConn) error {
			a, err := netip.ParseAddrPort(address)
			if err != nil || !reachable(a.Addr(), allow, net.InterfaceAddrs) {
				return errNotPublic
			}
			return nil
		},
	}
	return &Client{now: time.Now, http: &http.Client{
		Timeout: Within,
		Transport: &http.Transport{
			DialContext:            dialer.DialContext,
			TLSClientConfig:        &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:    connectIn,
			MaxResponseHeaderBytes: maxHeaders,
			MaxIdleConnsPerHost:    1,
			MaxIdleConns:           100,
			IdleConnTimeout:        time.Minute,
			DisableCompression:     true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Send delivers body, which is JSON. id names the delivery: another attempt at
// the same one has the same. The error is a *Failure, or that ctx is over.
func (c *Client) Send(ctx context.Context, to Target, id string, body []byte) error {
	_, err := c.post(ctx, to, id, body, "")
	return err
}

// Check asks whether whoever answers at an address has the secret, and so
// wants what is sent there. body is not a delivery and should be an empty one.
// The error is as Send's.
func (c *Client) Check(ctx context.Context, to Target, id string, body []byte) error {
	challenge := newChallenge()
	answer, err := c.post(ctx, to, id, body, challenge)
	if err != nil {
		return err
	}
	got := answer.Get(HeaderChallengeResponse)
	if got == "" {
		return &Failure{Text: "It answered, but without the header " + HeaderChallengeResponse + "."}
	}
	for _, s := range to.Secrets {
		want, err := Answer(s, challenge)
		if err != nil {
			return err
		}
		if hmac.Equal([]byte(want), []byte(got)) {
			return nil
		}
	}
	return &Failure{Text: "It answered with a " + HeaderChallengeResponse + " that does not fit the secret."}
}

// post makes a request and returns the headers of a good answer.
func (c *Client) post(ctx context.Context, to Target, id string, body []byte, challenge string) (http.Header, error) {
	now := c.now()
	signature, err := Sign(to.Secrets, id, now, body)
	if err != nil {
		return nil, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, to.URL, bytes.NewReader(body))
	if err != nil {
		return nil, &Failure{Text: "The address cannot be used.", cause: err}
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "goscape-webhooks")
	r.Header.Set(HeaderID, id)
	r.Header.Set(HeaderTimestamp, strconv.FormatInt(now.Unix(), 10))
	r.Header.Set(HeaderSignature, signature)
	if challenge != "" {
		r.Header.Set(HeaderChallenge, challenge)
	}
	answer, err := c.http.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Failure{Text: words(err), cause: err}
	}
	defer answer.Body.Close()
	_, _ = io.CopyN(io.Discard, answer.Body, maxAnswer)
	switch code := answer.StatusCode; {
	case code >= 200 && code < 300:
		return answer.Header, nil
	case code >= 300 && code < 400:
		return nil, &Failure{Text: fmt.Sprintf("It answered with a redirect (status %d), which is not followed.", code)}
	default:
		return nil, &Failure{
			Text: fmt.Sprintf("It answered with status %d.", code),
			Gone: code == http.StatusGone, RetryAfter: c.retryAfter(answer.Header.Get("Retry-After")),
		}
	}
}

// words is an error of the connection for the people at the other end. A name
// that leads into the operator's network sounds the same as one that leads
// nowhere: which names there are in there is nobody's business.
func words(err error) string {
	var (
		dns, isDNS   = errors.AsType[*net.DNSError](err)
		_, badCert   = errors.AsType[*tls.CertificateVerificationError](err)
		_, notTLS    = errors.AsType[tls.RecordHeaderError](err)
		wait, isWait = errors.AsType[net.Error](err)
	)
	switch {
	case errors.Is(err, errNotPublic) || (isDNS && dns.IsNotFound):
		return "Its name does not lead to an address on the public internet."
	case isDNS:
		return "Its name could not be looked up."
	case badCert:
		return "Its certificate is not one that is trusted for this name."
	case notTLS || errors.Is(err, http.ErrSchemeMismatch):
		return "It does not speak HTTPS as it should."
	case isWait && wait.Timeout():
		return "It did not answer in time."
	}
	return "The connection could not be made, or broke off."
}

// retryAfter reads the header of that name: seconds, or a time.
func (c *Client) retryAfter(raw string) time.Duration {
	if n, err := strconv.Atoi(raw); err == nil {
		return max(0, time.Duration(min(n, 1<<30))*time.Second)
	}
	if at, err := http.ParseTime(raw); err == nil {
		return max(0, at.Sub(c.now()))
	}
	return 0
}
