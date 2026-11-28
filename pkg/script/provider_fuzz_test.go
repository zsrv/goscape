package script

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

// describeTables writes a provider's tables the way the lift does.
func describeTables(p *Provider, n int) string {
	var scripts, names, keys []string
	lastID := map[*ScriptFile]int{}
	for id, f := range p.scripts {
		if f != nil {
			scripts = append(scripts, fmt.Sprintf("%d:%s", id, hex.EncodeToString([]byte(f.Name))))
			lastID[f] = id
		}
	}
	for name, f := range p.byName {
		names = append(names, fmt.Sprintf("%s=%d", hex.EncodeToString([]byte(name)), lastID[f]))
	}
	for key, f := range p.byKey {
		keys = append(keys, fmt.Sprintf("%d=%s", int32(key), hex.EncodeToString([]byte(f.Name))))
	}
	slices.Sort(names)
	slices.Sort(keys)
	return fmt.Sprintf("return %d slots %d scripts %s names %s keys %s", n, len(p.scripts), strings.Join(scripts, ","), strings.Join(names, ","), strings.Join(keys, ","))
}

// Parse does with every pack what ScriptProvider.parse does with it — the
// same tables, or -1 with the tables of the last load untouched — except
// where the reference exits or dies, where it returns the error that says so
// (still -1, tables still untouched).
func TestParseMatchesScriptProviderParse(t *testing.T) {
	corpus := readCorpus(t, "parse_fuzz.tsv.gz")
	if len(corpus) != 79 {
		t.Fatalf("corpus has %d cases, want 79", len(corpus))
	}
	seen := map[string]int{}
	for n, c := range corpus {
		datHex, idxHex, _ := strings.Cut(c[0], " ")
		dat, idx := unhex(t, datHex), unhex(t, idxHex)
		p := NewProvider(slog.New(slog.NewTextHandler(io.Discard, nil)))
		marker := &ScriptFile{Name: "marker", LookupKey: 7}
		p.Register(marker)
		kept := func() bool {
			return len(p.scripts) == 1 && p.scripts[0] == marker && p.byName["marker"] == marker && p.byKey[7] == marker && len(p.byName) == 1 && len(p.byKey) == 1
		}
		got, err := p.Parse(dat, idx)
		want := c[1]
		class := strings.Join(strings.Fields(want)[:2], " ")
		var ok bool
		switch {
		case strings.HasPrefix(want, "return -1 "):
			class = "return -1"
			ok = got == -1 && errors.Is(err, ErrScriptFailed) && kept() && want == "return -1 tables kept"
		case strings.HasPrefix(want, "return "):
			class = "return n"
			ok = err == nil && describeTables(p, got) == want
		case want == "exit 1":
			ok = got == -1 && (errors.Is(err, ErrNoServerCache) || errors.Is(err, ErrCompilerVersion)) && kept()
		case strings.HasPrefix(want, "throw "):
			// DEVIATION: the reference dies of an uncaught exception here
			class = "throw"
			ok = got == -1 && errors.Is(err, ErrPackTruncated) && kept()
		}
		seen[class]++
		if !ok {
			gotDesc := fmt.Sprintf("%d, %v, tables kept=%v", got, err, kept())
			if err == nil {
				gotDesc = describeTables(p, got)
			}
			t.Errorf("case %d: dat %s idx %s\n got %s\nwant %s", n, datHex, idxHex, gotDesc, want)
		}
	}
	// what the reference did with the 79: loaded 36, gave up on 13, exited
	// on 7, died on 23
	if want := map[string]int{"return n": 36, "return -1": 13, "exit 1": 7, "throw": 23}; !mapsEqual(seen, want) {
		t.Errorf("the reference's outcomes: %v, want %v", seen, want)
	}
}

func mapsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
