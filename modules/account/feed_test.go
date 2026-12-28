package account

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/feed"
)

// Each of an owner's characters can be kept out of the event feed, and nobody
// else's.
func TestSettingsFeed(t *testing.T) {
	_, s, srv, client, id, raw := authedPortal(t)
	ctx := t.Context()
	var chars []Character
	for _, name := range []string{"mod_ash", "zezima"} {
		ch, err := s.CreateCharacter(ctx, id, name, 5)
		if err != nil {
			t.Fatal(err)
		}
		chars = append(chars, ch)
	}
	other := seedVerifiedAccountWithCharacter(t, s, "other@example.com", "bob")
	theirs, err := s.CharactersByAccount(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	send := func(character int64, hide string) string {
		t.Helper()
		resp := postForm(t, client, srv.URL+"/settings/feed", url.Values{"csrf": {csrfToken(raw)}, "character": {strconv.FormatInt(character, 10)}, "hide": {hide}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d", resp.StatusCode)
		}
		return readBody(t, resp)
	}
	settings := func() string {
		t.Helper()
		resp, err := client.Get(srv.URL + "/settings/password")
		if err != nil {
			t.Fatal(err)
		}
		return readBody(t, resp)
	}
	inFeed := func() string {
		t.Helper()
		p, err := feed.Read(ctx, s.db, time.Now(), 0, feed.Filter{}, 100)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range p.Events {
			names = append(names, *e.Player.Name)
		}
		return strings.Join(names, ", ")
	}

	// Where there is no feed there is nothing to say about one.
	const section = "Your characters in the event feed"
	if strings.Contains(settings(), section) {
		t.Error("the page speaks of a feed that is not there")
	}
	if err := feed.Serving(ctx, s.db, time.Now()); err != nil {
		t.Fatal(err)
	}
	for i, account := range []int64{chars[0].GameAccountID, chars[1].GameAccountID, theirs[0].GameAccountID} {
		r := feed.Report{ID: strconv.Itoa(i), AccountID: account, At: time.Now(), LevelUp: feed.LevelUp{Skill: "attack", Level: 50}}
		if err := feed.Publish(ctx, s.db, time.Now(), []feed.Report{r}); err != nil {
			t.Fatal(err)
		}
	}
	if body := settings(); !strings.Contains(body, section) || strings.Count(body, "<td>in it</td>") != 2 || strings.Contains(body, "Bob") {
		t.Errorf("settings: %q", body)
	}
	if body := send(chars[0].ID, "1"); !strings.Contains(body, "is out of the event feed") || !strings.Contains(body, "<td>Mod Ash</td><td>kept out</td>") || !strings.Contains(body, "<td>Zezima</td><td>in it</td>") {
		t.Errorf("after keeping one out: %q", body)
	}
	if got := inFeed(); got != "Zezima, Bob" {
		t.Errorf("in the feed: %s", got)
	}

	// What is kept out can be seen, and let in again, when the feed is gone.
	if _, err := s.db.ExecContext(ctx, `UPDATE feed_state SET served_at = NULL`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(settings(), "<td>kept out</td>") {
		t.Error("the page does not say what is kept out")
	}

	for name, bad := range map[string][2]string{
		"somebody else's": {strconv.FormatInt(theirs[0].ID, 10), "1"}, "nobody's": {"999999", "1"}, "no number": {"zezima", "1"}, "no choice": {strconv.FormatInt(chars[1].ID, 10), ""},
	} {
		resp := postForm(t, client, srv.URL+"/settings/feed", url.Values{"csrf": {csrfToken(raw)}, "character": {bad[0]}, "hide": {bad[1]}})
		if body := readBody(t, resp); !strings.Contains(body, "pick one of your characters") {
			t.Errorf("%s: %q", name, body)
		}
	}
	if got := inFeed(); got != "Zezima, Bob" {
		t.Errorf("in the feed: %s", got)
	}

	if body := send(chars[0].ID, "0"); !strings.Contains(body, "in the event feed from now on") || strings.Contains(body, section) {
		t.Errorf("after letting it in: %q", body)
	}
	if cs, err := s.FeedCharacters(ctx, id); err != nil || len(cs) != 2 || cs[0].Hidden || cs[1].Hidden {
		t.Errorf("characters: %+v (%v)", cs, err)
	}
	if h, sh := auditActions(t, s, "account.feed_hide"), auditActions(t, s, "account.feed_show"); len(h) != 1 || len(sh) != 1 {
		t.Errorf("audit: %+v %+v", h, sh)
	}
}
