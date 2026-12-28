package developer

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

const (
	maxPurpose     = 1000
	maxAnswer      = 500
	minName        = 2
	maxName        = 40
	maxDescription = 500
	maxHomepage    = 200
)

// cleanName is the name of a team or an app as it is kept: one line, single
// spaces. problem says what is wrong with it, in words for whoever typed it.
//
// Such a name is shown to other people, later also to players who are asked
// whether an app may see their data. So it has nothing in it that is not
// seen: characters that take no space or turn the text around are what makes
// one name look like another.
func cleanName(raw string) (name, problem string) {
	name = strings.Join(strings.Fields(raw), " ")
	switch n := utf8.RuneCountInString(name); {
	case !printable(name, false):
		return name, "The name has characters in it that cannot be shown."
	case n < minName || n > maxName:
		return name, fmt.Sprintf("A name has %d to %d characters.", minName, maxName)
	}
	return name, ""
}

func printable(s string, lines bool) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) && (!lines || r != '\n') {
			return false
		}
	}
	return true
}

// appForm is what is asked about an app.
type appForm struct {
	Name, Description, Homepage string
}

func readAppForm(v url.Values) (f appForm, problem string) {
	f.Name, problem = cleanName(v.Get("name"))
	var bad string
	f.Description, bad = cleanText(v.Get("description"), "The description", maxDescription)
	f.Homepage = strings.TrimSpace(v.Get("homepage"))
	switch {
	case problem != "":
	case bad != "":
		problem = bad
	case f.Homepage != "" && !isWebAddress(f.Homepage):
		problem = "The website must be an address that begins with https:// or http://, or nothing."
	}
	return f, problem
}

func isWebAddress(s string) bool {
	u, err := url.Parse(s)
	return err == nil && len(s) <= maxHomepage && printable(s, false) &&
		(u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

// accessForm is what a team says when it asks for an API, or for a higher
// limit there.
type accessForm struct {
	PerMinute int
	Purpose   string
	Problem   string
}

func readAccessForm(v url.Values) (f accessForm) {
	f.Purpose, f.Problem = cleanText(v.Get("purpose"), "What your app does with it", maxPurpose)
	if raw := v.Get("per_minute"); raw != "" && f.Problem == "" {
		f.PerMinute, f.Problem = readPerMinute(raw)
	}
	return f
}

// cleanText is a text of several lines as it is kept. what names it in the
// problem.
func cleanText(raw, what string, most int) (text, problem string) {
	text = strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	switch {
	case !printable(text, true):
		return text, what + " has characters in it that cannot be shown."
	case utf8.RuneCountInString(text) > most:
		return text, fmt.Sprintf("%s can have %d characters.", what, most)
	}
	return text, ""
}

func readPerMinute(raw string) (n int, problem string) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 1 || n > apiaccess.MaxPerMinute {
		return n, fmt.Sprintf("The limit is a whole number from 1 to %d.", apiaccess.MaxPerMinute)
	}
	return n, ""
}
