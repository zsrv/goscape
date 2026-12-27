package website

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNews(t *testing.T) {
	dir := t.TempDir()
	writeNews(t, dir, "2026-12-01-first.md", "# The first\n\nOne.\n")
	writeNews(t, dir, "2026-12-20-second.md", "# The *second*\n\n- a list first\n\nThen **this**.\n\nAnd [a link](https://example.com/x).\n")
	writeNews(t, dir, "2026-12-28-tomorrow.md", "# Not yet\n\nSoon.\n")
	writeNews(t, dir, "2026-12-27-today.md", "# Today\n\nNow.\n")
	writeNews(t, dir, "README.txt", "not news")
	writeNews(t, dir, ".2026-12-02-draft.md", "# A draft\n")

	now := today
	var logged bytes.Buffer
	n := newNews(dir, slog.New(slog.NewTextHandler(&logged, nil)), func() time.Time { return now })
	slugs := func() string {
		var out []string
		for _, it := range n.published() {
			out = append(out, it.Slug)
		}
		return strings.Join(out, " ")
	}
	if got, want := slugs(), "2026-12-27-today 2026-12-20-second 2026-12-01-first"; got != want {
		t.Errorf("published: %q, want %q", got, want)
	}
	if logged.Len() > 0 {
		t.Errorf("logged something about a directory in order: %s", &logged)
	}
	if _, ok := n.bySlug("2026-12-28-tomorrow"); ok {
		t.Error("an item is served by its address before its day")
	}
	it, ok := n.bySlug("2026-12-20-second")
	if !ok {
		t.Fatal("an item is not found by its address")
	}
	if want := "<p>Then <strong>this</strong>.</p>\n"; string(it.Summary) != want {
		t.Errorf("summary %q, want the first paragraph %q", it.Summary, want)
	}
	if !strings.Contains(string(it.Body), `<a href="https://example.com/x">a link</a>`) || strings.Contains(string(it.Body), "<h1>") {
		t.Errorf("body: %s", it.Body)
	}

	// The next day, without anybody touching the directory.
	now = now.Add(24 * time.Hour)
	if got := slugs(); !strings.HasPrefix(got, "2026-12-28-tomorrow ") {
		t.Errorf("the next day: %q", got)
	}

	// A changed directory is read again once the old reading is old enough,
	// and one that is gone leaves the news as they were.
	writeNews(t, dir, "2026-12-26-late.md", "# Late\n\nAdded afterwards.\n")
	if got := slugs(); strings.Contains(got, "late") {
		t.Errorf("the directory was read again at once: %q", got)
	}
	now = now.Add(newsReload)
	if got := slugs(); !strings.Contains(got, "2026-12-26-late") {
		t.Errorf("the new item is missing: %q", got)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	now = now.Add(newsReload)
	if got := slugs(); !strings.Contains(got, "2026-12-26-late") {
		t.Errorf("the news went away with the directory: %q", got)
	}
	if !strings.Contains(logged.String(), "some of the news cannot be shown") {
		t.Error("the missing directory was not logged")
	}
}

// TestNews_FilesThatCannotBeUsed: each is named in the log, once, and the
// others are shown.
func TestNews_FilesThatCannotBeUsed(t *testing.T) {
	dir := t.TempDir()
	writeNews(t, dir, "2026-12-01-good.md", "# Good\n\nText.\n")
	writeNews(t, dir, "good.md", "# No date\n")
	writeNews(t, dir, "2026-12-01-Has Spaces.md", "# Name\n")
	writeNews(t, dir, "2026-13-41-odd.md", "# Date\n")
	writeNews(t, dir, "2026-12-02-untitled.md", "Text without a title.\n")
	writeNews(t, dir, "2026-12-03-empty.md", "")
	writeNews(t, dir, "2026-12-04-large.md", "# Large\n\n"+strings.Repeat("x", maxNewsFile))
	if err := os.Mkdir(filepath.Join(dir, "2026-12-05-folder.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	now := today
	var logged bytes.Buffer
	n := newNews(dir, slog.New(slog.NewTextHandler(&logged, nil)), func() time.Time { return now })
	if items := n.published(); len(items) != 1 || items[0].Title != "Good" {
		t.Errorf("published %v, want the good one alone", items)
	}
	for _, name := range []string{"good.md: the name", "Has Spaces.md", "2026-13-41-odd.md", "untitled.md: the first line", "empty.md", "large.md: larger", "folder.md: not a file"} {
		if !strings.Contains(logged.String(), name) {
			t.Errorf("the log does not say %q: %s", name, &logged)
		}
	}
	logged.Reset()
	now = now.Add(newsReload)
	n.published()
	if logged.Len() > 0 {
		t.Errorf("the same problems were logged again: %s", &logged)
	}
}

// TestNews_NothingRuns: what an item holds is shown, never run. The news are
// the operator's own, but they may be pasted from somewhere.
func TestNews_NothingRuns(t *testing.T) {
	it, err := parseNews([]byte("# <b>T</b>\n\nHello <script>alert(1)</script> [x](javascript:alert(1)) ![y](data:text/html,z)\n\n<iframe src=\"https://example.com\"></iframe>\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range []string{string(it.Body), string(it.Summary)} {
		for _, bad := range []string{"<script", "javascript:", "<iframe", "data:text"} {
			if strings.Contains(page, bad) {
				t.Errorf("%q came through: %s", bad, page)
			}
		}
	}
	if it.Title != "<b>T</b>" {
		t.Errorf("title %q: it is text, and the page escapes it", it.Title)
	}
}
