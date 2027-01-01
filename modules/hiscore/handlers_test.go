package hiscore

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/problem"
)

// newTestAPI builds an api over a fresh DB with a frozen clock.
func newTestAPI(t *testing.T) (*api, *gamedb.DB) {
	t.Helper()
	db := createTestDB(t)
	cfg := defaultConfig(t)
	cfg.Enable = true

	a, err := newAPI(cfg, NewStore(db), noopLogger())
	if err != nil {
		t.Fatalf("newAPI: %v", err)
	}
	a.now = func() time.Time { return testClock }
	return a, db
}

func doGET(t *testing.T, a *api, target string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a.register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestSkillsEndpoint(t *testing.T) {
	a, _ := newTestAPI(t)
	rec := doGET(t, a, "/v1/skills")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if rec.Header().Get("ETag") == "" {
		t.Error("ETag missing")
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age=60") {
		t.Errorf("Cache-Control = %q, want max-age=60", cc)
	}

	var body struct {
		Skills []Skill `json:"skills"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Skills) != 20 {
		t.Fatalf("got %d skills, want 20", len(body.Skills))
	}
	if body.Skills[0].Name != "attack" || body.Skills[0].Type != 1 {
		t.Errorf("first skill = %+v, want {Type:1 Name:attack}", body.Skills[0])
	}
}

func TestConditionalRequest_304(t *testing.T) {
	a, _ := newTestAPI(t)
	first := doGET(t, a, "/v1/skills")
	etag := first.Header().Get("ETag")

	mux := http.NewServeMux()
	a.register(mux)
	for _, c := range []struct {
		holds []string
		want  int
	}{
		{[]string{etag}, http.StatusNotModified},
		{[]string{"W/" + etag}, http.StatusNotModified},
		{[]string{`"other", W/"another",` + etag}, http.StatusNotModified},
		{[]string{`"other"`, etag}, http.StatusNotModified},
		{[]string{"*"}, http.StatusNotModified},
		{[]string{`"other"`}, http.StatusOK},
		{[]string{strings.Trim(etag, `"`)}, http.StatusOK},
		{[]string{""}, http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodGet, "/v1/skills", nil)
		req.Header["If-None-Match"] = c.holds
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != c.want || (rec.Body.Len() == 0) != (c.want == http.StatusNotModified) {
			t.Errorf("who holds %q: %d and %d bytes, want %d", c.holds, rec.Code, rec.Body.Len(), c.want)
		}
	}
}

func TestETagIsStableAcrossIdenticalRequests(t *testing.T) {
	a, _ := newTestAPI(t)
	first := doGET(t, a, "/v1/skills").Header().Get("ETag")
	second := doGET(t, a, "/v1/skills").Header().Get("ETag")
	if first != second {
		t.Errorf("ETag changed between identical requests: %q vs %q", first, second)
	}
}

func TestUnknownRoute_404JSON(t *testing.T) {
	a, _ := newTestAPI(t)
	rec := doGET(t, a, "/v1/nonsense")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	var body problem.Details
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v; body %s", err, rec.Body.String())
	}
	if body.Code != codeEndpointNotFound {
		t.Errorf("code = %q, want %q", body.Code, codeEndpointNotFound)
	}
}

func TestBackstopLimiter_429(t *testing.T) {
	db := createTestDB(t)
	cfg := defaultConfig(t)
	cfg.BackstopRate = 1
	a, err := newAPI(cfg, NewStore(db), noopLogger())
	if err != nil {
		t.Fatalf("newAPI: %v", err)
	}
	a.now = func() time.Time { return testClock }

	if rec := doGET(t, a, "/v1/skills"); rec.Code != http.StatusOK {
		t.Fatalf("first request: status %d, want 200", rec.Code)
	}
	rec := doGET(t, a, "/v1/skills")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second request: status %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 missing Retry-After")
	}
}

func TestPlayerEndpoint(t *testing.T) {
	a, db := newTestAPI(t)

	acct := insertAccount(t, db, "zezima", 0, nil)
	// 13,034,431 whole XP is stored as 130,344,310 tenths.
	insertHiscore(t, db, "hiscore_large", acct, "main", 0, 1893, 130_344_310, testClock)
	insertHiscore(t, db, "hiscore", acct, "main", 1, 99, 130_344_310, testClock)

	rec := doGET(t, a, "/v1/players/Zezima")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body.String())
	}

	var body playerResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if body.Player.Name != "Zezima" {
		t.Errorf("name = %q, want display form Zezima", body.Player.Name)
	}
	if body.Profile != "main" {
		t.Errorf("profile = %q, want main", body.Profile)
	}
	if body.Overall == nil {
		t.Fatal("overall = nil, want the aggregate entry")
	}
	if *body.Overall.XP != 13_034_431 {
		t.Errorf("overall xp = %d, want 13034431 (whole XP, x10 divided out)", *body.Overall.XP)
	}
	if len(body.Skills) != 20 {
		t.Fatalf("got %d skill entries, want all 20 enabled stats", len(body.Skills))
	}

	var attack, defence *skillEntry
	for i := range body.Skills {
		switch body.Skills[i].Name {
		case "attack":
			attack = &body.Skills[i]
		case "defence":
			defence = &body.Skills[i]
		}
	}
	if attack == nil || defence == nil {
		t.Fatal("attack and defence entries must both be present")
	}
	if !attack.Ranked {
		t.Error("attack: ranked = false, want true")
	}
	if attack.XP == nil || *attack.XP != 13_034_431 {
		t.Errorf("attack xp = %v, want 13034431", attack.XP)
	}
	if defence.Ranked {
		t.Error("defence: ranked = true, want false — no row below level 15")
	}
	if defence.XP != nil || defence.Rank != nil || defence.Level != nil {
		t.Errorf("defence: got xp=%v rank=%v level=%v, want all null",
			defence.XP, defence.Rank, defence.Level)
	}
}

// Name normalization: base37 safe-name round trip means these all
// address the same account.
func TestPlayerEndpoint_NameNormalization(t *testing.T) {
	a, db := newTestAPI(t)
	acct := insertAccount(t, db, "ze_zima", 0, nil)
	insertHiscore(t, db, "hiscore_large", acct, "main", 0, 100, 1_000_000, testClock)

	// A raw unescaped space in the target ("ZE ZIMA") is not usable here:
	// httptest.NewRequest builds a literal "GET <target> HTTP/1.0" request
	// line and http.ReadRequest splits it on the first space, so an
	// in-path space panics with "malformed HTTP version" before the
	// request ever reaches the mux. Percent-encoded, as any real client
	// would send it, exercises the same case+space normalization safely.
	for _, name := range []string{"ze_zima", "Ze_Zima", "Ze%20zima", "ZE%20ZIMA"} {
		rec := doGET(t, a, "/v1/players/"+name)
		if rec.Code != http.StatusOK {
			t.Errorf("GET /v1/players/%s: status %d, want 200", name, rec.Code)
		}
	}
}

func TestPlayerEndpoint_NotFound(t *testing.T) {
	a, db := newTestAPI(t)
	future := testClock.Add(24 * time.Hour)
	cheater := insertAccount(t, db, "cheater", 0, &future)
	modash := insertAccount(t, db, "modash", 2, nil)

	// Both fixtures carry real hiscore rows: without the visibility
	// filter in lookupAccount, either would return a populated
	// card (200), not a 404. Giving them rows is what makes this test
	// actually exercise the ban/staff predicate rather than the
	// unrelated never-exported branch that TestPlayerEndpoint_NeverExportedIs404
	// already covers.
	insertHiscore(t, db, "hiscore_large", cheater, "main", 0, 100, 1_000_000, testClock)
	insertHiscore(t, db, "hiscore", cheater, "main", 1, 99, 900_000, testClock)
	insertHiscore(t, db, "hiscore_large", modash, "main", 0, 200, 2_000_000, testClock)
	insertHiscore(t, db, "hiscore", modash, "main", 1, 99, 1_800_000, testClock)

	// Unknown, banned, and staff must all be indistinguishable 404s.
	for _, name := range []string{"nobody", "cheater", "modash"} {
		rec := doGET(t, a, "/v1/players/"+name)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET /v1/players/%s: status %d, want 404", name, rec.Code)
		}
	}
}

// publicID reads the id the database gave an account.
func publicID(t *testing.T, db *gamedb.DB, id int64) string {
	t.Helper()
	var out string
	if err := db.QueryRowContext(t.Context(), db.Rebind(`SELECT public_id FROM account WHERE id = ?`), id).Scan(&out); err != nil {
		t.Fatalf("public id of %d: %v", id, err)
	}
	return out
}

// The id finds the player it was given for, whatever they are called now, and
// follows the same rules on who is shown as the name does.
func TestPlayerEndpoint_ByID(t *testing.T) {
	a, db := newTestAPI(t)
	future := testClock.Add(24 * time.Hour)
	shown := insertAccount(t, db, "zezima", 0, nil)
	cheater := insertAccount(t, db, "cheater", 0, &future)
	modash := insertAccount(t, db, "modash", 2, nil)
	for _, id := range []int64{shown, cheater, modash} {
		insertHiscore(t, db, "hiscore_large", id, "main", 0, 100, 1_000_000, testClock)
	}
	id := publicID(t, db, shown)

	get := func(who string) (int, playerResponse) {
		t.Helper()
		rec := doGET(t, a, "/v1/players/"+who)
		var body playerResponse
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v", err)
			}
		}
		return rec.Code, body
	}
	for _, who := range []string{"zezima", id, strings.ToUpper(id)} {
		if status, body := get(who); status != http.StatusOK || body.Player != (player{ID: id, Name: "Zezima"}) {
			t.Errorf("%s: %d %+v, want %s and Zezima", who, status, body.Player, id)
		}
	}
	for _, who := range []string{publicID(t, db, cheater), publicID(t, db, modash), testPlayerID, id[:35]} {
		if status, _ := get(who); status != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", who, status)
		}
	}

	// A new name, the same id.
	if _, err := db.ExecContext(t.Context(), db.Rebind(`UPDATE account SET username = 'somebody' WHERE id = ?`), shown); err != nil {
		t.Fatal(err)
	}
	if status, body := get(id); status != http.StatusOK || body.Player != (player{ID: id, Name: "Somebody"}) {
		t.Errorf("after the rename: %d %+v", status, body.Player)
	}
	if status, _ := get("zezima"); status != http.StatusNotFound {
		t.Errorf("the old name: %d, want 404", status)
	}
}

// goscape's own number for an account is nobody's business: it is not in a
// reply, and not in a cursor, which can be decoded.
func TestAccountIDIsNotGivenAway(t *testing.T) {
	a, db := newTestAPI(t)
	if _, err := db.ExecContext(t.Context(), `INSERT INTO account (id, username, password) VALUES (987654, 'zezima', 'x')`); err != nil {
		t.Fatal(err)
	}
	insertHiscore(t, db, "hiscore", 987654, "main", 1, 99, 130_344_310, testClock)

	board := doGET(t, a, "/v1/leaderboards/attack?limit=1").Body.String()
	var page leaderboardResponse
	if err := json.Unmarshal([]byte(board), &page); err != nil {
		t.Fatal(err)
	}
	if page.Entries[0].Player.ID != publicID(t, db, 987654) {
		t.Errorf("entry: %+v", page.Entries[0])
	}
	cursor, err := base64.RawURLEncoding.DecodeString(page.NextCursor)
	if err != nil || len(cursor) == 0 {
		t.Fatalf("cursor %q: %v", page.NextCursor, err)
	}
	for what, text := range map[string]string{
		"board": board, "cursor": string(cursor), "card": doGET(t, a, "/v1/players/zezima").Body.String(),
	} {
		if strings.Contains(text, "987654") {
			t.Errorf("the %s has the account id in it: %s", what, text)
		}
	}
}

func TestPlayerEndpoint_NeverExportedIs404(t *testing.T) {
	a, db := newTestAPI(t)
	insertAccount(t, db, "freshman", 0, nil)

	rec := doGET(t, a, "/v1/players/freshman")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for an account with no exported rows", rec.Code)
	}
}

func TestPlayerEndpoint_LastModified(t *testing.T) {
	a, db := newTestAPI(t)
	acct := insertAccount(t, db, "zezima", 0, nil)
	newest := testClock.Add(-2 * time.Hour)
	insertHiscore(t, db, "hiscore_large", acct, "main", 0, 100, 1_000_000, testClock.Add(-5*time.Hour))
	insertHiscore(t, db, "hiscore", acct, "main", 1, 99, 900_000, newest)

	rec := doGET(t, a, "/v1/players/zezima")
	got := rec.Header().Get("Last-Modified")
	if want := newest.UTC().Format(http.TimeFormat); got != want {
		t.Errorf("Last-Modified = %q, want %q (newest row in the response)", got, want)
	}
}

// A dead database must produce an opaque 500, not a panic and not a
// leak of SQL or internal identifiers.
func TestPlayerEndpoint_DatabaseFailure(t *testing.T) {
	a, db := newTestAPI(t)
	insertAccount(t, db, "zezima", 0, nil)

	if err := db.Close(); err != nil {
		t.Fatalf("closing db: %v", err)
	}

	rec := doGET(t, a, "/v1/players/zezima")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}

	var body problem.Details
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v; body %s", err, rec.Body.String())
	}
	if body.Code != codeInternalError {
		t.Errorf("code = %q, want %q", body.Code, codeInternalError)
	}
	for _, leak := range []string{"SELECT", "hiscore", "account_id", "sql"} {
		if strings.Contains(body.Detail, leak) {
			t.Errorf("error message %q leaks internals (%q)", body.Detail, leak)
		}
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store — errors must not be cached at the edge", cc)
	}
}

func TestLeaderboardEndpoint(t *testing.T) {
	a, db := newTestAPI(t)
	seedBoard(t, db, "main", 1, 10)

	rec := doGET(t, a, "/v1/leaderboards/attack?limit=3&offset=2")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body.String())
	}

	var body leaderboardResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Skill != "attack" {
		t.Errorf("skill = %q, want attack", body.Skill)
	}
	if len(body.Entries) != 3 {
		t.Fatalf("got %d entries, want 3", len(body.Entries))
	}
	if body.Entries[0].Rank != 3 {
		t.Errorf("first rank = %d, want 3 (offset 2)", body.Entries[0].Rank)
	}
	if body.NextCursor == "" {
		t.Error("nextCursor empty, want a token — more rows remain")
	}
}

func TestLeaderboardEndpoint_Overall(t *testing.T) {
	a, db := newTestAPI(t)
	seedBoard(t, db, "main", 0, 3)

	rec := doGET(t, a, "/v1/leaderboards/overall")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	var body leaderboardResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Entries) != 3 {
		t.Errorf("got %d entries from hiscore_large, want 3", len(body.Entries))
	}
}

func TestLeaderboardEndpoint_XPIsWhole(t *testing.T) {
	a, db := newTestAPI(t)
	acct := insertAccount(t, db, "zezima", 0, nil)
	insertHiscore(t, db, "hiscore", acct, "main", 1, 99, 130_344_310, testClock)

	rec := doGET(t, a, "/v1/leaderboards/attack")
	var body leaderboardResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Entries[0].XP != 13_034_431 {
		t.Errorf("xp = %d, want 13034431 (whole XP)", body.Entries[0].XP)
	}
}

func TestLeaderboardEndpoint_NextCursorEmptyAtEnd(t *testing.T) {
	a, db := newTestAPI(t)
	seedBoard(t, db, "main", 1, 3)

	rec := doGET(t, a, "/v1/leaderboards/attack?limit=10")
	var body leaderboardResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.NextCursor != "" {
		t.Errorf("nextCursor = %q, want empty at end of board", body.NextCursor)
	}
}

func TestLeaderboardEndpoint_CursorWalkReachesAllRanks(t *testing.T) {
	a, db := newTestAPI(t)
	seedBoard(t, db, "main", 1, 12)

	var viaCursor []boardEntry
	target := "/v1/leaderboards/attack?limit=5"
	for {
		rec := doGET(t, a, target)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", target, rec.Code)
		}
		var body leaderboardResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		viaCursor = append(viaCursor, body.Entries...)
		if body.NextCursor == "" {
			break
		}
		if len(viaCursor) > 12 {
			t.Fatalf("the cursor does not get on: %d entries of 12", len(viaCursor))
		}
		target = "/v1/leaderboards/attack?limit=5&cursor=" + url.QueryEscape(body.NextCursor)
	}

	if len(viaCursor) != 12 {
		t.Fatalf("cursor walk returned %d entries, want 12", len(viaCursor))
	}
	for i, e := range viaCursor {
		if e.Rank != int64(i+1) {
			t.Errorf("entry %d: rank = %d, want %d", i, e.Rank, i+1)
		}
	}
}

// The interesting boundary is a board that is an exact multiple of the
// page size: the final page comes back full, so it still emits a
// nextCursor, and the follow-up request (page 4, past the end) must
// come back empty with no cursor rather than looping forever.
func TestLeaderboardEndpoint_CursorWalkExactMultiple(t *testing.T) {
	a, db := newTestAPI(t)
	seedBoard(t, db, "main", 1, 12)

	var viaCursor []boardEntry
	target := "/v1/leaderboards/attack?limit=4"
	pages := 0
	for {
		pages++
		if pages > 10 {
			t.Fatalf("did not terminate after %d pages", pages)
		}
		rec := doGET(t, a, target)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", target, rec.Code)
		}
		var body leaderboardResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		viaCursor = append(viaCursor, body.Entries...)
		if body.NextCursor == "" {
			break
		}
		target = "/v1/leaderboards/attack?limit=4&cursor=" + url.QueryEscape(body.NextCursor)
	}

	if len(viaCursor) != 12 {
		t.Fatalf("cursor walk returned %d entries, want 12", len(viaCursor))
	}
	for i, e := range viaCursor {
		if e.Rank != int64(i+1) {
			t.Errorf("entry %d: rank = %d, want %d", i, e.Rank, i+1)
		}
	}
}

// A board that is not there is a 404 with a code of its own, whether the name
// was never one or is that of a stat the game has turned off.
func TestLeaderboardEndpoint_UnknownSkill(t *testing.T) {
	a, _ := newTestAPI(t)
	for _, skill := range []string{"nonsense", "stat19", "Attack"} {
		rec := doGET(t, a, "/v1/leaderboards/"+skill)
		var body problem.Details
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if rec.Code != http.StatusNotFound || body.Code != codeSkillNotFound {
			t.Errorf("%s: %d %q, want 404 %s", skill, rec.Code, body.Code, codeSkillNotFound)
		}
	}
}

func TestLeaderboardEndpoint_BadRequests(t *testing.T) {
	a, _ := newTestAPI(t)

	tests := []struct {
		name   string
		target string
	}{
		{"limit above max", "/v1/leaderboards/attack?limit=101"},
		{"zero limit", "/v1/leaderboards/attack?limit=0"},
		{"negative limit", "/v1/leaderboards/attack?limit=-1"},
		{"non-numeric limit", "/v1/leaderboards/attack?limit=abc"},
		{"negative offset", "/v1/leaderboards/attack?offset=-1"},
		{"offset past max rank", "/v1/leaderboards/attack?offset=500000&limit=25"},
		{"offset near max int64 overflows the deep-offset guard", "/v1/leaderboards/attack?offset=9223372036854775807&limit=25"},
		{"offset and cursor together", "/v1/leaderboards/attack?offset=5&cursor=abc"},
		{"offset present but empty, with cursor", "/v1/leaderboards/attack?offset=&cursor=abc"},
		{"malformed cursor", "/v1/leaderboards/attack?cursor=!!!"},
		{"empty profile", "/v1/leaderboards/attack?profile="},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := doGET(t, a, tc.target)
			// "empty profile" falls back to the configured default and is valid.
			if tc.name == "empty profile" {
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200 (empty profile falls back to default)", rec.Code)
				}
				var body leaderboardResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("decode: %v", err)
				}
				if body.Profile != "main" {
					t.Errorf("profile = %q, want main (fell back to configured default, not a literal empty profile)", body.Profile)
				}
				return
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body %s", rec.Code, rec.Body.String())
			}
			var body problem.Details
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if body.Code != codeInvalidParameter {
				t.Errorf("code = %q, want %q", body.Code, codeInvalidParameter)
			}
		})
	}
}

// An unknown profile is a valid query that simply has no rows.
func TestLeaderboardEndpoint_UnknownProfileIsEmpty(t *testing.T) {
	a, db := newTestAPI(t)
	seedBoard(t, db, "main", 1, 3)

	rec := doGET(t, a, "/v1/leaderboards/attack?profile=nosuchprofile")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body leaderboardResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Entries) != 0 {
		t.Errorf("got %d entries, want 0", len(body.Entries))
	}
}
