package feed

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/dskit/middleware"
	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/problem"
	"github.com/zsrv/goscape/pkg/ratelimit"
)

// openAPISpec is the OpenAPI description of this API, served as it is at
// /v1/openapi.yaml. openapi_test.go holds it to the handlers.
//
//go:embed openapi.yaml
var openAPISpec []byte

// OpenAPI is that description, for the developer portal to show.
func OpenAPI() []byte { return slices.Clone(openAPISpec) }

// Error codes (problem.Details.Code). These are part of the public contract,
// and so are the ones about a token, which are pkg/apiaccess's.
const (
	codeEndpointNotFound = "EndpointNotFound"
	codeInvalidParameter = "InvalidParameter"
	codeCursorExpired    = "CursorExpired"
	codeTooManyStreams   = "TooManyStreams"
	codeServerFull       = "ServerFull"
	codeInternalError    = "InternalError"
)

const (
	defaultLimit = 100
	maxLimit     = 500
	// maxPlayers is how many players one request can ask for.
	maxPlayers = 100
	// testPrefix is where the test environment is. It has an address of its
	// own, as the hiscores' has.
	testPrefix = "/test"
)

// api is one environment's part of the HTTP surface.
type api struct {
	env       apiaccess.Environment
	src       source
	hub       *hub
	cfg       Config
	sourceIPs *middleware.SourceIPExtractor
	strangers *ratelimit.Limiter // addresses, by the unknown tokens they send
	gate      *apiaccess.Gate
	streams   *streams
	metrics   *apiaccess.Metrics
	log       *slog.Logger
}

// newAPIs makes both environments. The gate, the streams and the limits are
// the same for both; the gate tells them apart.
func newAPIs(cfg Config, live, test source, gate *apiaccess.Gate, log *slog.Logger) ([]*api, error) {
	sourceIPs, err := middleware.NewSourceIPs(cfg.Server.LogSourceIPsHeader, cfg.Server.LogSourceIPsRegex, cfg.Server.LogSourceIPsFull)
	if err != nil {
		return nil, fmt.Errorf("source IP extractor: %w", err)
	}
	m, err := apiaccess.NewMetrics(cfg.Meter, "feed")
	if err != nil {
		return nil, fmt.Errorf("metrics: %w", err)
	}
	open, err := newStreams(cfg)
	if err != nil {
		return nil, fmt.Errorf("metrics: %w", err)
	}
	strangers := ratelimit.New()
	var out []*api
	for _, e := range []struct {
		env apiaccess.Environment
		src source
	}{{apiaccess.Production, live}, {apiaccess.Test, test}} {
		out = append(out, &api{
			env: e.env, src: e.src, hub: newHub(e.src, log.With("environment", string(e.env))),
			cfg: cfg, sourceIPs: sourceIPs, strangers: strangers, gate: gate, streams: open, metrics: m, log: log,
		})
	}
	return out, nil
}

// register wires the routes. Every route goes through guard, but for the
// API's description, which is no secret.
func (a *api) register(mux *http.ServeMux) {
	prefix := ""
	if a.env == apiaccess.Test {
		prefix = testPrefix
	}
	mux.HandleFunc("GET "+prefix+"/v1/events", a.guard(a.handleEvents))
	mux.HandleFunc("GET "+prefix+"/v1/events/stream", a.guard(a.handleStream))
	mux.HandleFunc("GET "+prefix+"/v1/openapi.yaml", a.handleOpenAPI)
	mux.HandleFunc(prefix+"/", func(w http.ResponseWriter, r *http.Request) {
		a.writeError(w, http.StatusNotFound, codeEndpointNotFound,
			"There is nothing to GET at this address. /v1/openapi.yaml describes what there is.")
	})
}

// clientIP prefers the header that the config names, which is how the address
// is found behind a gateway, and falls back to the socket's peer.
func (a *api) clientIP(r *http.Request) string {
	if ip := a.sourceIPs.Get(r); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// caller is who a request that was let through is from.
type caller struct {
	*apiaccess.App
	token string
}

// guard lets a request with a good token through to h, or answers it. Every
// reply says when this version of the API ends, once that is decided.
func (a *api) guard(h func(http.ResponseWriter, *http.Request, caller)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		over := a.gate.Announce(r.Context(), w.Header())
		token, registered := apiaccess.Bearer(r)
		if !registered {
			a.metrics.Request(r.Context(), a.env, false, false)
			a.refuse(w, cmp.Or(over, a.gate.Required()))
			return
		}
		app, err := a.gate.Admit(r.Context(), token, a.env, func() bool {
			return a.cfg.BackstopRate == 0 || a.strangers.Allow(a.clientIP(r), a.cfg.BackstopRate, time.Minute)
		})
		if refusal, ok := errors.AsType[*apiaccess.Refusal](err); ok {
			a.metrics.Request(r.Context(), a.env, true, false)
			a.log.Debug("app refused", slog.String("code", refusal.Code), slog.String("ip", a.clientIP(r)))
			a.refuse(w, refusal)
			return
		}
		if err != nil {
			a.internal(w, "admit app", err)
			return
		}
		a.metrics.Request(r.Context(), a.env, true, true)
		h(w, r, caller{app, token})
	}
}

func (a *api) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	if over := a.gate.Announce(r.Context(), w.Header()); over != nil {
		a.refuse(w, over)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/yaml; charset=utf-8")
	h.Set("Cache-Control", "public, max-age=60")
	if _, err := w.Write(a.gate.Ending(r.Context()).Document(openAPISpec)); err != nil {
		a.log.Debug("writing response", slog.Any("err", err))
	}
}

// eventList is a page of the feed.
type eventList struct {
	Events     []events.Event `json:"events"`
	NextCursor string         `json:"nextCursor"`
	HasMore    bool           `json:"hasMore"`
}

func (a *api) handleEvents(w http.ResponseWriter, r *http.Request, _ caller) {
	q, ok := a.query(w, r)
	if !ok {
		return
	}
	f, ok := a.filter(w, q)
	if !ok {
		return
	}
	limit, after := defaultLimit, events.FromStart
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxLimit {
			a.badParameter(w, fmt.Sprintf("limit must be a whole number from 1 to %d.", maxLimit))
			return
		}
		limit = n
	}
	if raw := q.Get("cursor"); raw != "" {
		if after, ok = a.cursor(w, "cursor", raw); !ok {
			return
		}
	}
	p, err := a.src.read(r.Context(), after, f, limit)
	if err != nil {
		a.notRead(w, err)
		return
	}
	body, err := json.Marshal(eventList{Events: append([]events.Event{}, p.Events...), NextCursor: strconv.FormatInt(p.Next, 10), HasMore: p.More})
	if err != nil {
		a.internal(w, "encode events", err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	if _, err := w.Write(body); err != nil {
		a.log.Debug("writing response", slog.Any("err", err))
	}
}

// query reads the address's query, which a client can write so that a part of
// it would be dropped without a word.
func (a *api) query(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		a.badParameter(w, "The part of the address after the question mark cannot be read. Escape what is in it.")
		return nil, false
	}
	return q, true
}

// filter reads which events are asked for.
func (a *api) filter(w http.ResponseWriter, q url.Values) (f events.Filter, ok bool) {
	for _, t := range q["type"] {
		if !slices.Contains(events.Types, t) {
			a.badParameter(w, "type must be one of "+strings.Join(events.Types, ", ")+". Send it more than once for more than one.")
			return f, false
		}
		f.Types = append(f.Types, t)
	}
	if len(q["player"]) > maxPlayers {
		a.badParameter(w, fmt.Sprintf("player may be sent up to %d times. Ask without it and pick out the players yourself.", maxPlayers))
		return f, false
	}
	for _, p := range q["player"] {
		id, err := uuid.Parse(p)
		if err != nil {
			a.badParameter(w, "player must be a player's id, and not a name. The hiscores API finds the id for a name.")
			return f, false
		}
		f.Players = append(f.Players, id.String())
	}
	return f, true
}

// cursor reads a place in the feed.
func (a *api) cursor(w http.ResponseWriter, name, raw string) (int64, bool) {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 || raw != strconv.FormatInt(n, 10) {
		a.badParameter(w, name+" must be the id of an event or an earlier nextCursor, unchanged.")
		return 0, false
	}
	return n, true
}

// notRead answers for a place in the feed that cannot be gone on from, or a
// feed that cannot be read.
func (a *api) notRead(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, events.ErrGone):
		a.writeError(w, http.StatusBadRequest, codeCursorExpired,
			fmt.Sprintf("Events are kept for %d days, and some that came after this place are gone. Start again without a cursor.", int(events.Keep.Hours()/24)))
	case errors.Is(err, events.ErrAhead):
		a.badParameter(w, "The feed has not reached this place yet. It is another deployment's, or the other environment's. Start again without a cursor.")
	default:
		a.internal(w, "read events", err)
	}
}

func (a *api) badParameter(w http.ResponseWriter, detail string) {
	a.writeError(w, http.StatusBadRequest, codeInvalidParameter, detail)
}

func (a *api) writeError(w http.ResponseWriter, status int, code, detail string) {
	if err := problem.Write(w, problem.New(status, code, detail)); err != nil {
		a.log.Debug("writing error response", slog.Any("err", err))
	}
}

func (a *api) refuse(w http.ResponseWriter, r *apiaccess.Refusal) {
	if err := r.Write(w); err != nil {
		a.log.Debug("writing error response", slog.Any("err", err))
	}
}

// internal logs the cause and answers without it.
func (a *api) internal(w http.ResponseWriter, what string, err error) {
	if errors.Is(err, context.Canceled) {
		a.log.Debug(what, slog.Any("err", err)) // whoever asked has gone
	} else {
		a.log.Error(what, slog.Any("err", err))
	}
	a.writeError(w, http.StatusInternalServerError, codeInternalError, "The server failed to answer. Try again later.")
}
