package playerdata

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/base64"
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

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/dskit/middleware"
	"github.com/zsrv/goscape/pkg/experience"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/objtype"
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
	codeInternalError    = "InternalError"
)

const (
	defaultLimit = 200
	maxLimit     = 1000
	// testPrefix is where the test environment is. It has an address of its
	// own, as the hiscores' has.
	testPrefix = "/test"
)

// The lengths of time that a history can be asked for in.
const (
	intervalHour = "Hour"
	intervalDay  = "Day"
)

// source is where histories come from: the database, or what is made up for
// the test environment.
type source interface {
	read(ctx context.Context, p apiaccess.Player, q experience.Query) ([]experience.Interval, bool, error)
}

type database struct{ db *gamedb.DB }

func (d database) read(ctx context.Context, p apiaccess.Player, q experience.Query) ([]experience.Interval, bool, error) {
	q.AccountID = p.Account
	return experience.Read(ctx, d.db, q)
}

// api is one environment's part of the HTTP surface.
type api struct {
	env       apiaccess.Environment
	src       source
	cfg       Config
	sourceIPs *middleware.SourceIPExtractor
	strangers *ratelimit.Limiter // addresses, by the new tokens they send
	gate      *apiaccess.Gate
	metrics   *apiaccess.Metrics
	now       func() time.Time
	log       *slog.Logger
}

// newAPIs makes both environments. The gate and the limits are the same for
// both; the gate tells them apart.
func newAPIs(cfg Config, db *gamedb.DB, gate *apiaccess.Gate, now func() time.Time, log *slog.Logger) ([]*api, error) {
	sourceIPs, err := middleware.NewSourceIPs(cfg.Server.LogSourceIPsHeader, cfg.Server.LogSourceIPsRegex, cfg.Server.LogSourceIPsFull)
	if err != nil {
		return nil, fmt.Errorf("source IP extractor: %w", err)
	}
	m, err := apiaccess.NewMetrics(cfg.Meter, "playerdata")
	if err != nil {
		return nil, fmt.Errorf("metrics: %w", err)
	}
	live := &api{env: apiaccess.Production, src: database{db}, cfg: cfg, sourceIPs: sourceIPs, strangers: ratelimit.New(), gate: gate, metrics: m, now: now, log: log}
	test := *live
	test.env, test.src = apiaccess.Test, madeUp{cfg.Profile}
	return []*api{live, &test}, nil
}

// register wires the routes. Every route goes through guard, but for the
// API's description, which is no secret.
func (a *api) register(mux *http.ServeMux) {
	prefix := ""
	if a.env == apiaccess.Test {
		prefix = testPrefix
	}
	mux.HandleFunc("GET "+prefix+"/v1/player", a.guard(a.handlePlayer))
	mux.HandleFunc("GET "+prefix+"/v1/player/experience", a.guard(a.handleExperience))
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

// guard lets a request with a player's token through to h, or answers it.
// Every reply says when this version of the API ends, once that is decided.
func (a *api) guard(h func(http.ResponseWriter, *http.Request, apiaccess.Player)) http.HandlerFunc {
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
		h(w, r, app.Player)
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

// player is how a response names a character, as in the hiscores.
type player struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type playerResponse struct {
	Player player `json:"player"`
}

func (a *api) handlePlayer(w http.ResponseWriter, _ *http.Request, p apiaccess.Player) {
	a.writeJSON(w, playerResponse{player{p.ID, p.Name}})
}

type historyEntry struct {
	Start    time.Time `json:"start"`
	Skill    string    `json:"skill"`
	XPGained tenths    `json:"xpGained"`
	XP       int64     `json:"xp"`
	Level    int       `json:"level"`
}

type historyResponse struct {
	Player     player         `json:"player"`
	Profile    string         `json:"profile"`
	Interval   string         `json:"interval"`
	Entries    []historyEntry `json:"entries"`
	NextCursor string         `json:"nextCursor"`
}

// tenths is an amount of experience as the game counts it, written as points.
type tenths int64

func (t tenths) MarshalJSON() ([]byte, error) {
	if t%10 == 0 {
		return strconv.AppendInt(nil, int64(t/10), 10), nil
	}
	return fmt.Appendf(nil, "%d.%d", t/10, t%10), nil
}

// skills are the names of the skills that a player can gain experience in.
var skills = func() (names []string) {
	for stat, enabled := range objtype.PlayerStatEnabled {
		if enabled {
			names = append(names, objtype.PlayerStatNames[stat])
		}
	}
	return names
}()

func (a *api) handleExperience(w http.ResponseWriter, r *http.Request, p apiaccess.Player) {
	// A client can write the address so that a part of it would be dropped
	// without a word.
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		a.badParameter(w, "The part of the address after the question mark cannot be read. Escape what is in it.")
		return
	}
	interval, q, problem := a.historyQuery(params)
	if problem != "" {
		a.badParameter(w, problem)
		return
	}
	list, more, err := a.src.read(r.Context(), p, q)
	if err != nil {
		a.internal(w, "read history", err)
		return
	}
	out := historyResponse{Player: player{p.ID, p.Name}, Profile: q.Profile, Interval: interval, Entries: []historyEntry{}}
	for _, i := range list {
		out.Entries = append(out.Entries, historyEntry{Start: experience.HourStart(i.Hour), Skill: i.Skill, XPGained: tenths(i.Gained), XP: i.Total / 10, Level: i.Level})
	}
	if more {
		out.NextCursor = encodeCursor(list[len(list)-1].Place)
	}
	a.writeJSON(w, out)
}

// historyQuery reads which part of the history is asked for. problem is what
// is wrong with it, for whoever asked, and "" when nothing is.
func (a *api) historyQuery(params url.Values) (interval string, q experience.Query, problem string) {
	now := a.now()
	q = experience.Query{Profile: a.cfg.Profile, Limit: defaultLimit, From: experience.Hour(now.Add(-experience.Keep)) + 1, To: experience.Hour(now) + 1}
	if p := params.Get("profile"); p != "" {
		q.Profile = p
	}
	if q.Skill = params.Get("skill"); q.Skill != "" && !slices.Contains(skills, q.Skill) {
		return "", q, "skill must be one of " + strings.Join(skills, ", ") + "."
	}
	hours := int64(1)
	switch interval = params.Get("interval"); interval {
	case "":
		interval = intervalHour
	case intervalHour:
	case intervalDay:
		q.Daily, hours = true, 24
	default:
		return "", q, "interval must be " + intervalHour + " or " + intervalDay + "."
	}
	// What begins from the one time on and before the other.
	for _, bound := range []struct {
		name string
		hour *int64
	}{{"from", &q.From}, {"to", &q.To}} {
		if raw := params.Get(bound.name); raw != "" {
			at, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return "", q, bound.name + " must be a time like 2026-12-28T00:00:00Z. Escape the + of an offset as %2B."
			}
			given := experience.Hour(at.Add(time.Hour - time.Nanosecond))
			if bound.name == "from" {
				*bound.hour = max(*bound.hour, given)
			} else {
				*bound.hour = min(*bound.hour, given)
			}
		}
		*bound.hour = (*bound.hour + hours - 1) / hours * hours
	}
	if raw := params.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxLimit {
			return "", q, fmt.Sprintf("limit must be a whole number from 1 to %d.", maxLimit)
		}
		q.Limit = n
	}
	if raw := params.Get("cursor"); raw != "" {
		place, ok := decodeCursor(raw)
		if !ok {
			return "", q, "cursor must be the nextCursor of an earlier page, unchanged. Start again without it."
		}
		q.After = &place
	}
	return interval, q, ""
}

// A cursor says where a page ended. Whoever holds it can read it, and there is
// nothing in it that was not on the page.
func encodeCursor(p experience.Place) string {
	return base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, "%d %s", p.Hour, p.Skill))
}

func decodeCursor(raw string) (p experience.Place, ok bool) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return p, false
	}
	hour, skill, _ := strings.Cut(string(b), " ")
	p.Hour, err = strconv.ParseInt(hour, 10, 64)
	p.Skill = skill
	return p, err == nil && slices.Contains(skills, skill)
}

// writeJSON answers with a player's own data, which is for whoever asked and
// for no cache on the way.
func (a *api) writeJSON(w http.ResponseWriter, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		a.internal(w, "encode response", err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "private, no-store")
	if _, err := w.Write(body); err != nil {
		a.log.Debug("writing response", slog.Any("err", err))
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
