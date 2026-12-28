package developer

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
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
	f.Description = strings.TrimSpace(strings.ReplaceAll(v.Get("description"), "\r\n", "\n"))
	f.Homepage = strings.TrimSpace(v.Get("homepage"))
	switch {
	case problem != "":
	case !printable(f.Description, true):
		problem = "The description has characters in it that cannot be shown."
	case utf8.RuneCountInString(f.Description) > maxDescription:
		problem = fmt.Sprintf("The description can have %d characters.", maxDescription)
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
