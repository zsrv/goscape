package website

import (
	"log/slog"
	"net/http"

	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

// visitor is who is looking at a page. The website logs nobody in; who it is
// comes from the account portal (pkg/portallogin).
type visitor struct {
	LoggedIn   bool
	Name       string // the name they go by, "" when they have not picked one
	Characters []character
	CSRF       string // for the portal's logout form
}

type character struct {
	Name string // as shown
	Slug string // as in the address of its hiscores
}

// visitor asks the portal whose session r carries. When the portal cannot
// say, the page is served as to somebody who is not logged in: the news and
// the hiscores do not depend on it.
func (s *site) visitor(r *http.Request) visitor {
	sess, err := s.portal.Session(r)
	if err != nil && r.Context().Err() == nil {
		s.log.Warn("the account portal did not say who is logged in", slog.Any("err", err))
	}
	if sess == nil {
		return visitor{}
	}
	v := visitor{LoggedIn: true, Name: sess.DisplayName, CSRF: sess.CSRF}
	for _, name := range sess.Characters {
		v.Characters = append(v.Characters, character{Name: jstring.ToDisplayName(name), Slug: jstring.ToSafeName(name)})
	}
	return v
}
