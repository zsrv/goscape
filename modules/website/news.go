package website

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// The news is a directory of Markdown files, written by whoever runs the
// server. There is no page to write news on: the website writes nothing at
// all, so a hole in it cannot be used to publish anything.
//
// A file is named after its date and its address, 2026-12-27-new-world.md,
// and starts with its title as a heading of the first level ("# A new
// world"). What follows is the item; its first paragraph also stands on the
// front page. An item dated in the future appears when its day (UTC) comes.
// HTML in a file is left out, and so are links that are not web addresses.

var newsFile = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})-([a-z0-9]+(?:-[a-z0-9]+)*)\.md$`)

const (
	// newsReload is how old the news may be before the directory is read
	// again.
	newsReload = 15 * time.Second
	// maxNewsFile bounds one item.
	maxNewsFile = 256 << 10
)

type newsItem struct {
	Slug    string // the file's name without .md
	Title   string
	Date    time.Time
	Summary template.HTML // the first paragraph
	Body    template.HTML // all of it, without the title
}

type news struct {
	dir string
	log *slog.Logger
	now func() time.Time

	mu       sync.Mutex
	loadedAt time.Time
	items    []newsItem // newest first, future ones included
	problems string     // what was last logged, so it is logged once
}

func newNews(dir string, log *slog.Logger, now func() time.Time) *news {
	return &news{dir: dir, log: log, now: now}
}

// published is the news up to today, newest first.
func (n *news) published() []newsItem {
	if n.dir == "" {
		return nil
	}
	now := n.now().UTC()
	n.mu.Lock()
	defer n.mu.Unlock()
	if age := now.Sub(n.loadedAt); age >= newsReload || age < 0 {
		n.load()
		n.loadedAt = now
	}
	first := slices.IndexFunc(n.items, func(it newsItem) bool { return !it.Date.After(now) })
	if first < 0 {
		return nil
	}
	return n.items[first:]
}

// bySlug is a published item.
func (n *news) bySlug(slug string) (newsItem, bool) {
	items := n.published()
	i := slices.IndexFunc(items, func(it newsItem) bool { return it.Slug == slug })
	if i < 0 {
		return newsItem{}, false
	}
	return items[i], true
}

// load reads the directory. A file it cannot use is left out and named in
// the log; a directory it cannot read leaves the news as they were.
func (n *news) load() {
	entries, err := os.ReadDir(n.dir)
	if err != nil {
		n.report([]string{err.Error()})
		return
	}
	var (
		items    []newsItem
		problems []string
	)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".md") {
			continue
		}
		it, err := readNews(n.dir, name)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		items = append(items, it)
	}
	slices.SortFunc(items, func(a, b newsItem) int {
		return cmp.Or(b.Date.Compare(a.Date), cmp.Compare(a.Slug, b.Slug))
	})
	n.items = items
	n.report(problems)
}

func (n *news) report(problems []string) {
	s := strings.Join(problems, "; ")
	if s != "" && s != n.problems {
		n.log.Warn("some of the news cannot be shown", slog.String("dir", n.dir), slog.String("problems", s))
	}
	n.problems = s
}

func readNews(dir, name string) (newsItem, error) {
	m := newsFile.FindStringSubmatch(name)
	if m == nil {
		return newsItem{}, errors.New("the name must be a date and an address in lower-case letters, digits and hyphens, such as 2026-12-27-new-world.md")
	}
	date, err := time.Parse(time.DateOnly, m[1])
	if err != nil {
		return newsItem{}, fmt.Errorf("%s is no date", m[1])
	}
	path := filepath.Join(dir, name)
	info, err := os.Stat(path)
	if err != nil {
		return newsItem{}, err
	}
	if !info.Mode().IsRegular() {
		return newsItem{}, errors.New("not a file")
	}
	if info.Size() > maxNewsFile {
		return newsItem{}, fmt.Errorf("larger than %d KiB", maxNewsFile>>10)
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return newsItem{}, err
	}
	it, err := parseNews(src)
	if err != nil {
		return newsItem{}, err
	}
	it.Slug, it.Date = strings.TrimSuffix(name, ".md"), date
	return it, nil
}

// parseNews turns an item's Markdown into its title and its pages. goldmark
// leaves raw HTML and javascript: links out unless told otherwise, which is
// what makes the result fit to be served as it is.
func parseNews(src []byte) (newsItem, error) {
	md := goldmark.New()
	doc := md.Parser().Parse(text.NewReader(src))
	h, ok := doc.FirstChild().(*ast.Heading)
	if !ok || h.Level != 1 {
		return newsItem{}, errors.New(`the first line must be the title, such as "# A new world"`)
	}
	title := strings.TrimSpace(string(h.Lines().Value(src)))
	if title == "" {
		return newsItem{}, errors.New("the title is empty")
	}
	doc.RemoveChild(doc, h)

	var body, summary bytes.Buffer
	if err := md.Renderer().Render(&body, src, doc); err != nil {
		return newsItem{}, err
	}
	for c := doc.FirstChild(); c != nil; c = c.NextSibling() {
		if c.Kind() == ast.KindParagraph {
			if err := md.Renderer().Render(&summary, src, c); err != nil {
				return newsItem{}, err
			}
			break
		}
	}
	return newsItem{
		Title:   title,
		Body:    template.HTML(body.String()),
		Summary: template.HTML(summary.String()),
	}, nil
}
