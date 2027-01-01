package account

import (
	"net/http"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// Software that uses goscape's APIs for itself and not for a player: the apps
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
	if !p.rl.Allow("apptoken:"+p.limitKey(r), appTokenLimit, appTokenWindow) {
		p.tooManyTokens(w)
		return
	}
	id, secret, _, e := clientCredentials(r)
	if e != nil {
		fail(*e)
		return
	}
	t, err := apiaccess.Issue(r.Context(), p.store.db, p.now(), id, secret, r.PostForm.Get("scope"))
	p.answerApp(w, id, t, err, fail, internal)
}
