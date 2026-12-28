package account

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// Software that uses goscape's APIs for itself and not for a person: the apps
// registered in the developer portal (modules/developer). They get their
// tokens at the same endpoint as everybody else, by OAuth's client
// credentials grant (RFC 6749, section 4.4), because giving out tokens is the
// account portal's and nobody else's. What an app is given access to is
// decided in the developer portal; the rules are pkg/apiaccess.
//
// Unlike logging people in this has no setting: without the developer portal
// there are no apps, and everybody is refused.

// An app needs one token an hour. The limit is on addresses, before anything
// is looked up, so that guessing costs the database nothing.
const (
	appTokenLimit  = 60
	appTokenWindow = time.Minute
)

func (p *portal) handleAppToken(w http.ResponseWriter, r *http.Request, fail func(oidcError), internal func(string, error)) {
	if !p.rl.Allow("apptoken:"+p.clientIP(r), appTokenLimit, appTokenWindow) {
		w.Header().Set("Retry-After", "60")
		p.writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "temporarily_unavailable",
			"error_description": "too many requests for tokens; a token is good for an hour, so keep it and use it again"})
		return
	}
	id, secret, _, e := clientCredentials(r)
	if e != nil {
		fail(*e)
		return
	}
	t, err := apiaccess.Issue(r.Context(), p.store.db, p.now(), id, secret, r.PostForm.Get("scope"))
	switch scope, noScope := errors.AsType[*apiaccess.ScopeError](err); {
	case errors.Is(err, apiaccess.ErrClient):
		fail(oidcError{"invalid_client", "no app has this client id and secret"})
	case errors.Is(err, apiaccess.ErrOff):
		fail(oidcError{"unauthorized_client", "the app's access is paused; its page in the developer portal says why"})
	case noScope:
		fail(oidcError{"invalid_scope", scope.Error()})
	case err != nil:
		internal("app", err)
	default:
		p.log.Debug("token for an app", slog.String("client_id", id), slog.String("scope", t.Scope))
		p.writeJSON(w, http.StatusOK, map[string]any{
			"access_token": t.Raw, "token_type": "Bearer", "expires_in": int(t.TTL.Seconds()), "scope": t.Scope,
		})
	}
}
