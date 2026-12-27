package account

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"
)

// Throwaway mailboxes: providers that hand one to anybody, for minutes,
// without asking anything. An address there is verified like any other and
// says nothing about the person.

//go:embed disposable_domains.txt
var disposableDomainsFile string

// disposableDomains is the built-in list.
var disposableDomains = sync.OnceValue(func() map[string]struct{} {
	m := make(map[string]struct{}, 16<<10)
	for line := range strings.SplitSeq(disposableDomainsFile, "\n") {
		if line = strings.TrimSpace(line); line != "" && line[0] != '#' {
			m[line] = struct{}{}
		}
	}
	return m
})

// DisposableEmailConfig corrects the built-in list of throwaway-mail
// providers. An entry covers the domain and everything below it.
type DisposableEmailConfig struct {
	Extra []string `yaml:"extra"` // also throwaway
	Allow []string `yaml:"allow"` // not throwaway, whatever the lists say
}

func (c DisposableEmailConfig) validate() error {
	for _, l := range []struct {
		name string
		list []string
	}{{"extra", c.Extra}, {"allow", c.Allow}} {
		for _, d := range l.list {
			if d == "" || d != strings.ToLower(d) || strings.ContainsAny(d, "@/: \t*") || strings.HasPrefix(d, ".") || strings.HasSuffix(d, ".") {
				return fmt.Errorf("account: disposable_email.%s entry %q must be a bare lower-case domain such as \"example.com\"", l.name, d)
			}
		}
	}
	return nil
}

// disposable reports whether email is at a provider of throwaway mailboxes.
func (c DisposableEmailConfig) disposable(email string) bool {
	_, domain, ok := strings.Cut(NormalizeEmail(email), "@")
	if !ok {
		return false
	}
	domain = strings.TrimSuffix(domain, ".")
	covers := func(list []string, d string) bool {
		for _, e := range list {
			if e == d {
				return true
			}
		}
		return false
	}
	// The domain itself, then each one above it: the nearest entry decides.
	for d := domain; ; {
		if covers(c.Allow, d) {
			return false
		}
		if _, listed := disposableDomains()[d]; listed || covers(c.Extra, d) {
			return true
		}
		if _, d, ok = strings.Cut(d, "."); !ok {
			return false
		}
	}
}

// mailboxOf is the address with what providers ignore taken out: a "+tag",
// and for Gmail the dots and the second name of the domain. Two addresses
// with the same result reach the same mailbox.
func mailboxOf(email string) string {
	local, domain, _ := strings.Cut(NormalizeEmail(email), "@")
	if base, _, tagged := strings.Cut(local, "+"); tagged && base != "" {
		local = base
	}
	if domain == "gmail.com" || domain == "googlemail.com" {
		domain = "gmail.com"
		if bare := strings.ReplaceAll(local, ".", ""); bare != "" {
			local = bare
		}
	}
	return local + "@" + domain
}
