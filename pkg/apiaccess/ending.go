package apiaccess

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// A version of an API comes to its end in two steps, each an administrator's
// decision in the developer portal (modules/developer) and neither to be taken
// back:
//
//  1. It is deprecated, with the day it ends on. Whoever uses it goes on as
//     before, and is told: with every reply (Announce), in the portal, and by
//     mail (Warnings, sent by modules/account). Nobody new gets access: who
//     is given it from then on has it to the other versions only.
//  2. From that day on it answers nothing. For at least QuietFor it can still
//     be let go on, by moving the day: that is when somebody shows up who
//     has read none of it. Then it can be retired, which is for good.
//
// The day can be put off and never brought forward: software was planned by
// it.

// Version is a major version of one of the APIs: what is under /v1 there.
type Version struct {
	API   string // as the developer portal has it in addresses
	Name  string // of the API, for people
	Major int
	// Permission is what opens it. The versions of an API share one, so an
	// app that has access to one has it to the next as well, unasked; only
	// one that is deprecated already is not opened by access that is given
	// from then on (late). Of what is a player's own (Personal) it is also
	// what the player has said yes to: a version that shows more of them than
	// the one before needs a permission of its own, for which they are asked.
	Permission string
}

var (
	HiscoresV1   = Version{"hiscores", "Hiscores", 1, HiscoresRead}
	FeedV1       = Version{"feed", "Event feed", 1, FeedRead}
	PlayerDataV1 = Version{"playerdata", "Player data", 1, ExperienceRead}

	versions = []Version{HiscoresV1, FeedV1, PlayerDataV1}
)

// Versions lists them all.
func Versions() []Version { return slices.Clone(versions) }

// Pretend has the list include one more version until undo is called. It is
// for tests of what holds once an API has two. Call it before anything runs
// that reads the list.
func Pretend(v Version) (undo func()) {
	was := versions
	versions = append(slices.Clone(was), v)
	return func() { versions = was }
}

// Beside are the other versions that v's permission opens.
func (v Version) Beside() []Version {
	return slices.DeleteFunc(Versions(), func(o Version) bool { return o == v || o.Permission != v.Permission })
}

// Slug is the version in addresses of the developer portal: that of the first
// is the API's name alone.
func (v Version) Slug() string {
	if v.Major == 1 {
		return v.API
	}
	return v.API + "-v" + strconv.Itoa(v.Major)
}

// String is the version as people type it to confirm: "hiscores v1".
func (v Version) String() string { return v.API + " v" + strconv.Itoa(v.Major) }

// Title is the version in a sentence: "version 1 of the Hiscores API".
func (v Version) Title() string { return fmt.Sprintf("version %d of the %s API", v.Major, v.Name) }

const (
	// EndingNotice is the least time between the announcement and the end.
	EndingNotice = 30 * 24 * time.Hour
	// QuietFor is how long a version has answered nothing before it can be
	// retired.
	QuietFor = 7 * 24 * time.Hour
)

// CodeVersionRetired is what a version answers with from its end on.
const CodeVersionRetired = "VersionRetired"

// Ending is how a version comes to its end. The zero value is of one that
// nobody is ending.
type Ending struct {
	Deprecated time.Time // since when
	Ends       time.Time // from when on it answers nothing
	Retired    time.Time // when that was made final
	Instead    string    // what to use in its place, for people
	Page       string    // what the developer portal says about it
}

func (e Ending) IsDeprecated() bool        { return !e.Deprecated.IsZero() }
func (e Ending) IsRetired() bool           { return !e.Retired.IsZero() }
func (e Ending) IsOver(now time.Time) bool { return e.IsDeprecated() && !now.Before(e.Ends) }

// Day is a day as people read it.
func Day(t time.Time) string { return t.UTC().Format("2 January 2006") }

const endingColumns = `deprecated_at, ends_at, retired_at, instead, page`

func scanEnding(scan func(...any) error, more ...any) (e Ending, err error) {
	var retired sql.NullTime
	err = scan(append(more, &e.Deprecated, &e.Ends, &retired, &e.Instead, &e.Page)...)
	e.Retired = retired.Time
	return e, err
}

// Querier is the database, or a transaction in it.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// EndingOf reads how a version comes to its end.
func EndingOf(ctx context.Context, db *gamedb.DB, q Querier, v Version) (Ending, error) {
	e, err := scanEnding(q.QueryRowContext(ctx, db.Rebind(`SELECT `+endingColumns+` FROM api_ending WHERE api = ? AND version = ?`), v.API, v.Major).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Ending{}, nil
	}
	if err != nil {
		return Ending{}, fmt.Errorf("apiaccess: ending of %s: %w", v, err)
	}
	return e, nil
}

// Endings reads them for all versions. Those that nobody is ending are not in
// it.
func Endings(ctx context.Context, db *gamedb.DB) (map[Version]Ending, error) {
	rows, err := db.QueryContext(ctx, `SELECT api, version, `+endingColumns+` FROM api_ending`)
	if err != nil {
		return nil, fmt.Errorf("apiaccess: endings: %w", err)
	}
	defer rows.Close()
	out := map[Version]Ending{}
	for rows.Next() {
		var api string
		var major int
		e, err := scanEnding(rows.Scan, &api, &major)
		if err != nil {
			return nil, fmt.Errorf("apiaccess: endings: %w", err)
		}
		if i := slices.IndexFunc(versions, func(v Version) bool { return v.API == api && v.Major == major }); i >= 0 {
			out[versions[i]] = e
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("apiaccess: endings: %w", err)
	}
	return out, nil
}

// Lasting is, of the versions that a permission opens, the one that is there
// the longest, and how it ends: the zero value while there is one that nobody
// is ending. It is what access that is given now is good for.
func Lasting(ctx context.Context, db *gamedb.DB, q Querier, permission string) (last Version, ending Ending, err error) {
	for _, v := range versions {
		if v.Permission != permission {
			continue
		}
		e, err := EndingOf(ctx, db, q, v)
		if err != nil {
			return Version{}, Ending{}, err
		}
		if last.Major == 0 || !e.IsDeprecated() || ending.IsDeprecated() && e.Ends.After(ending.Ends) {
			last, ending = v, e
		}
	}
	return last, ending, nil
}

// Opens is whether access that an app was given at that time opens the
// version, the end of which it is: nobody new gets to use what is ending.
func (e Ending) Opens(given time.Time) bool { return !e.IsDeprecated() || !given.After(e.Deprecated) }

// late is that Opens is false, of the grant g and the version's row e in
// api_ending. It is NULL when there is no such row.
const late = `e.deprecated_at < g.granted_at`

// MovedAfter is after how many days without a request to a version an app
// that uses another one has moved on.
const MovedAfter = 7

// movedOn is that the app a has moved on from v, with its parameters: in
// production another version has answered it lately, and of v it wants
// nothing, in neither environment. An app that asks for nothing at all has
// not moved on: it may be one that seldom does.
func movedOn(v Version, now time.Time) (condition string, args []any) {
	const asked = `EXISTS (SELECT 1 FROM developer_usage u JOIN developer_client c ON c.client_id = u.client_id
		WHERE c.app_id = a.id AND u.permission = ? AND u.day > ? AND `
	since := now.UTC().AddDate(0, 0, -MovedAfter).Format(time.DateOnly)
	condition = asked + `u.version <> ? AND u.requests > 0 AND c.environment = 'production') AND NOT ` + asked + `u.version = ?)`
	args = []any{v.Permission, since, v.Major, v.Permission, since, v.Major}
	if v.API == FeedV1.API {
		condition += ` AND NOT EXISTS (SELECT 1 FROM developer_webhook h JOIN developer_client c ON c.client_id = h.client_id
			WHERE c.app_id = a.id AND h.version = ? AND h.state <> 'off')`
		args = append(args, v.Major)
	}
	return "(" + condition + ")", args
}

// Using lists the apps whose access opens a version, by their public ids, and
// says of each whether it has moved on to another. account is whose teams'
// apps are meant, 0 for everybody's.
func Using(ctx context.Context, db *gamedb.DB, now time.Time, v Version, account int64) (map[string]bool, error) {
	moved, args := movedOn(v, now)
	rows, err := db.QueryContext(ctx, db.Rebind(`SELECT a.public_id, `+moved+` FROM developer_grant g JOIN developer_app a ON a.id = g.app_id
		LEFT JOIN api_ending e ON e.api = ? AND e.version = ?
		WHERE g.permission = ? AND NOT COALESCE(`+late+`, FALSE)
			AND (CAST(? AS BIGINT) = 0 OR EXISTS (SELECT 1 FROM developer_member m WHERE m.team_id = a.team_id AND m.account_id = ?))`),
		append(args, v.API, v.Major, v.Permission, account, account)...)
	if err != nil {
		return nil, fmt.Errorf("apiaccess: apps that use %s: %w", v, err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var app string
		var moved bool
		if err := rows.Scan(&app, &moved); err != nil {
			return nil, fmt.Errorf("apiaccess: apps that use %s: %w", v, err)
		}
		out[app] = moved
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("apiaccess: apps that use %s: %w", v, err)
	}
	return out, nil
}

// refusal is what the version answers once it is over.
func (e Ending) refusal(v Version) *Refusal {
	return &Refusal{Status: http.StatusGone, Code: CodeVersionRetired,
		Detail: fmt.Sprintf("Version %d of the %s API ended on %s. %s", v.Major, v.Name, Day(e.Ends), e.Instead)}
}

// Announce puts on a reply what software can find out by itself: since when
// the version is deprecated (RFC 9745), when it ends (RFC 8594) and where to
// read about it. It is not nil when the version is over; then that is the
// answer to every request, whoever it is from. Call it first.
func (g *Gate) Announce(ctx context.Context, h http.Header) *Refusal {
	e := g.Ending(ctx)
	if !e.IsDeprecated() {
		return nil
	}
	h.Set("Deprecation", "@"+strconv.FormatInt(e.Deprecated.Unix(), 10))
	h.Set("Sunset", e.Ends.UTC().Format(http.TimeFormat))
	h.Add("Link", "<"+e.Page+`>; rel="deprecation"; type="text/html"`)
	if e.IsOver(g.now()) {
		return e.refusal(g.version)
	}
	return nil
}

// Ending is how the version behind this gate comes to its end, as it was a
// few seconds ago. While the database does not answer it is what it was
// before: an API is not to end, or to come back, because of that.
func (g *Gate) Ending(ctx context.Context) Ending {
	g.mu.Lock()
	e, fresh := g.ending, g.now().Before(g.endingUntil)
	g.mu.Unlock()
	if fresh {
		return e
	}
	now, err := EndingOf(ctx, g.db, g.db, g.version)
	if err != nil {
		if ctx.Err() == nil {
			g.log.Warn("not known whether this version of the API is ending; going by what was known", slog.Any("err", err))
		}
		now = e
	}
	if ctx.Err() != nil { // whoever asked has gone, and nothing was found out
		return now
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ending, g.endingUntil = now, g.now().Add(lookAgain)
	return now
}

// Document is the version's OpenAPI document as it is to be read now: one
// that is ending says so, to people and to the programs that make code from
// it.
func (e Ending) Document(doc []byte) []byte {
	if !e.IsDeprecated() {
		return doc
	}
	const about = "  description: |\n"
	notice := fmt.Sprintf("    **This version is deprecated and ends on %s.** From then on it answers\n    nothing but `410`. %s\n\n", Day(e.Ends), strings.Join(strings.Fields(e.Instead), " "))
	var out bytes.Buffer
	for line := range bytes.Lines(doc) {
		out.Write(line)
		switch {
		case notice != "" && string(line) == about: // the document's own is the first
			out.WriteString(notice)
			notice = ""
		case bytes.HasPrefix(line, []byte("      operationId: ")):
			out.WriteString("      deprecated: true\n")
		}
	}
	return out.Bytes()
}

// Notice is how close the end is that somebody is told of. Each is told once:
// one who hears of it late hears the last of them.
type Notice int

const (
	NoticeDeprecated Notice = iota // it has an end
	NoticeMonth                    // it is 30 days away
	NoticeWeek                     // 7 days
	NoticeOver                     // it is there
)

func (e Ending) notice(now time.Time) Notice {
	switch left := e.Ends.Sub(now); {
	case left <= 0:
		return NoticeOver
	case left <= 7*24*time.Hour:
		return NoticeWeek
	case left <= 30*24*time.Hour:
		return NoticeMonth
	}
	return NoticeDeprecated
}

// Warning is what one person is to be told about one version: they lead a
// team whose apps have access to it and have not moved on to another.
type Warning struct {
	Version   Version
	Ending    Ending
	Notice    Notice
	Moved     bool // they were told of another day before
	AccountID int64
	Email     string
	Apps      []string // names

	was sql.NullInt64 // the notice they had
	of  sql.NullTime  // and the end it was about
}

// Warnings lists what has yet to be said. Claim each before it is sent.
func Warnings(ctx context.Context, db *gamedb.DB, now time.Time) ([]Warning, error) {
	endings, err := Endings(ctx, db)
	if err != nil {
		return nil, err
	}
	var out []Warning
	for _, v := range versions {
		e, ok := endings[v]
		if !ok || e.IsRetired() {
			continue
		}
		list, err := warningsOf(ctx, db, now, v, e)
		if err != nil {
			return nil, fmt.Errorf("apiaccess: warnings for %s: %w", v, err)
		}
		out = append(out, list...)
	}
	return out, nil
}

func warningsOf(ctx context.Context, db *gamedb.DB, now time.Time, v Version, e Ending) (out []Warning, err error) {
	moved, args := movedOn(v, now)
	rows, err := db.QueryContext(ctx, db.Rebind(`SELECT p.id, p.email, a.name, w.notice, w.ends_at
		FROM developer_grant g JOIN developer_app a ON a.id = g.app_id JOIN developer_member m ON m.team_id = a.team_id AND m.role = 'lead'
		JOIN portal_account p ON p.id = m.account_id AND p.status = 'active' AND p.email_verified = 1
		JOIN api_ending e ON e.api = ? AND e.version = ?
		LEFT JOIN api_ending_told w ON w.api = e.api AND w.version = e.version AND w.account_id = p.id
		WHERE g.permission = ? AND NOT `+late+` AND NOT `+moved+` ORDER BY p.id, LOWER(a.name), a.id`),
		append([]any{v.API, v.Major, v.Permission}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notice := e.notice(now)
	for rows.Next() {
		w := Warning{Version: v, Ending: e, Notice: notice}
		var app string
		if err := rows.Scan(&w.AccountID, &w.Email, &app, &w.was, &w.of); err != nil {
			return nil, err
		}
		w.Moved = w.of.Valid && !w.of.Time.Equal(e.Ends)
		if w.was.Valid && !w.Moved && Notice(w.was.Int64) >= notice {
			continue
		}
		if n := len(out); n > 0 && out[n-1].AccountID == w.AccountID {
			out[n-1].Apps = append(out[n-1].Apps, app)
			continue
		}
		w.Apps = []string{app}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Claim notes that w is being told now. It is false when another process was
// faster.
func (w Warning) Claim(ctx context.Context, db *gamedb.DB) (bool, error) {
	n, err := exec(ctx, db, db, "note a warning", `INSERT INTO api_ending_told (api, version, account_id, ends_at, notice) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (api, version, account_id) DO UPDATE SET ends_at = excluded.ends_at, notice = excluded.notice
		WHERE api_ending_told.ends_at <> excluded.ends_at OR api_ending_told.notice < excluded.notice`,
		w.Version.API, w.Version.Major, w.AccountID, w.Ending.Ends.UTC(), int(w.Notice))
	if gamedb.IsForeignKeyViolation(err) { // the account was deleted just now
		return false, nil
	}
	return n > 0, err
}

// Unclaim is for a warning that could not be sent: it is due again.
func (w Warning) Unclaim(ctx context.Context, db *gamedb.DB) error {
	where, args := ` WHERE api = ? AND version = ? AND account_id = ? AND ends_at = ? AND notice = ?`,
		[]any{w.Version.API, w.Version.Major, w.AccountID, w.Ending.Ends.UTC(), int(w.Notice)}
	if !w.was.Valid {
		_, err := exec(ctx, db, db, "take back a warning", `DELETE FROM api_ending_told`+where, args...)
		return err
	}
	_, err := exec(ctx, db, db, "take back a warning", `UPDATE api_ending_told SET ends_at = ?, notice = ?`+where, append([]any{w.of.Time.UTC(), w.was.Int64}, args...)...)
	return err
}
