package account

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// everyValue reads the whole database: "table.column=value" for every value
// in it. What a deleted account must not have left behind is looked for here,
// so a table added later is covered without being named.
func everyValue(t *testing.T, db *gamedb.DB) []string {
	t.Helper()
	query := func(q string) (cols []string, out [][]any) {
		t.Helper()
		rows, err := db.QueryContext(t.Context(), q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		defer rows.Close()
		cols, _ = rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			for i := range vals {
				vals[i] = new(any)
			}
			if err := rows.Scan(vals...); err != nil {
				t.Fatal(err)
			}
			for i := range vals {
				vals[i] = *vals[i].(*any)
			}
			out = append(out, vals)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return cols, out
	}
	list := `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`
	if db.Rebind("?") != "?" { // PostgreSQL
		list = `SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema()`
	}
	var out []string
	_, tables := query(list)
	for _, row := range tables {
		table := fmt.Sprint(row[0])
		cols, values := query(`SELECT * FROM "` + table + `"`)
		for _, r := range values {
			for i, v := range r {
				if b, ok := v.([]byte); ok {
					v = string(b)
				}
				out = append(out, fmt.Sprintf("%s.%s=%v", table, cols[i], v))
			}
		}
	}
	return out
}

func deletionForm(raw string, more url.Values) url.Values {
	f := cloneValues(more)
	f.Set("csrf", csrfToken(raw))
	return f
}

// The whole of it: asked for with the password, told by mail, shown on the
// pages, reminded of, carried out, and gone from every table but for what is
// meant to stay.
func TestAccountDeletion_Flow(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	mailer := p.mailer.(*recordingMailer)
	ctx := t.Context()
	clock := time.Now()
	p.now = func() time.Time { return clock }
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, s.db.Rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	// An account that has used everything there is.
	const discordID, address, network = "D-314159", "203.0.113.77", "203.0.113.0/24"
	for _, name := range []string{"zezima", "banned_one"} {
		if _, err := s.CreateCharacter(ctx, id, name, 5); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := s.ClaimMailbox(ctx, id, "a@example.com", clock); err != nil || !ok {
		t.Fatal(ok, err)
	}
	mineChars, err := s.CharactersByAccount(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetDisplayName(ctx, id, mineChars[0].ID, clock); err != nil {
		t.Fatal(err)
	}
	other := seedVerifiedAccountWithCharacter(t, s, "other@example.com", "friend")
	gameID := func(name string) (id int64) {
		t.Helper()
		if err := s.db.QueryRowContext(ctx, s.db.Rebind(`SELECT id FROM account WHERE username = ?`), name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	mine, theirs := gameID("zezima"), gameID("friend")
	now := clock.UTC()
	banUntil := now.Add(1000 * time.Hour).Truncate(time.Second)
	if err := s.LinkIdentity(ctx, id, "discord", discordID, "BobOnDiscord"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TouchKnownNetwork(ctx, id, network, now); err != nil {
		t.Fatal(err)
	}
	if err := s.EnableMailStep(ctx, id, now); err != nil {
		t.Fatal(err)
	}
	if err := s.PutMailCode(ctx, id, "123456", now.Add(24*365*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.PutOIDCGrant(ctx, id, "forum", "openid", now); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateOIDCCode(ctx, "code", oidcCode{AccountID: id, ClientID: "forum", AuthTime: now, ExpiresAt: now.Add(24 * 365 * time.Hour)}, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.RedeemOIDCCode(ctx, "code", &oidcCode{AccountID: id, ClientID: "forum"}, "token", now, now.Add(24*365*time.Hour)); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := s.AppendAudit(ctx, id, "identity.link", accountTarget(id), "discord:"+discordID+"; ip="+address); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendAudit(ctx, 0, "character.ban", "character:banned_one", "in game, staff=mod until=x"); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE account SET banned_until = ? WHERE username = 'banned_one'`, banUntil)
	exec(`UPDATE account SET staff_mod_level = 2, registration_ip = ? WHERE username = 'zezima'`, address)
	for _, who := range []int64{mine, theirs} {
		exec(`INSERT INTO session (session_uuid, account_id, profile, login_time, remote_address) VALUES (?, ?, 'main', ?, ?)`,
			fmt.Sprintf("00000000-0000-0000-0000-%012d", who), who, now, map[bool]string{true: address, false: "198.51.100.1"}[who == mine])
		exec(`INSERT INTO account_login (account_id, profile, node_id, logged_in) VALUES (?, 'main', 1, 0)`, who)
		exec(`INSERT INTO hiscore (account_id, profile, type, level, value, date) VALUES (?, 'main', 1, 50, 1013330, ?)`, who, now)
		exec(`INSERT INTO hiscore_large (account_id, profile, type, level, value, date) VALUES (?, 'main', 0, 50, 1013330, ?)`, who, now)
		exec(`INSERT INTO experience_hour (account_id, profile, hour, skill, gained, total, level, last_at) VALUES (?, 'main', 1, 'mining', 1, 1, 1, ?)`, who, now)
		exec(`INSERT INTO feed_event (seq, origin_id, type, account_id, at, stored_at, data) VALUES (?, ?, 'LevelUp', ?, ?, ?, '{}')`, who, fmt.Sprint(who), who, now, now)
	}
	// Only some revisions have the old log of login attempts.
	attempts, err := s.db.HasTable(ctx, "login")
	if err != nil {
		t.Fatal(err)
	}
	if attempts {
		exec(`INSERT INTO login (uuid, account_id, world, timestamp, ip) VALUES ('u1', ?, 1, ?, ?)`, mine, now, address)
	}
	exec(`INSERT INTO friendlist (profile, account_id, friend_account_id) VALUES ('main', ?, ?)`, mine, theirs)
	exec(`INSERT INTO friendlist (profile, account_id, friend_account_id) VALUES ('main', ?, ?)`, theirs, mine)
	exec(`INSERT INTO ignorelist (profile, account_id, value) VALUES ('main', ?, 'someone')`, mine)

	// Their part in the developer portal (modules/developer): a team of
	// their own, and what they made in one that has others in it.
	exec(`INSERT INTO developer_team (id, public_id, name, personal_account_id, created_at) VALUES (7001, 't1', 'Personal', ?, ?)`, id, now)
	exec(`INSERT INTO developer_team (id, public_id, name, created_at) VALUES (7002, 't2', 'Shared', ?)`, now)
	for i, m := range []struct{ team, account int64 }{{7001, id}, {7002, id}, {7002, other}} {
		exec(`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) VALUES (?, ?, ?, 'lead', ?)`, fmt.Sprintf("m%d", i), m.team, m.account, now)
	}
	for i, team := range []int64{7001, 7002} {
		app, client := 8001+int64(i), fmt.Sprintf("client-%d", i)
		exec(`INSERT INTO developer_app (id, public_id, team_id, name, description, created_by, created_at) VALUES (?, ?, ?, ?, 'x', ?, ?)`, app, fmt.Sprintf("a%d", i), team, fmt.Sprintf("app %d", i), id, now)
		exec(`INSERT INTO developer_client (client_id, app_id, environment) VALUES (?, ?, 'test')`, client, app)
		exec(`INSERT INTO developer_secret (public_id, client_id, slot, secret_hash, hint, created_by, created_at) VALUES (?, ?, 1, ?, 'x', ?, ?)`, client, client, client, id, now)
	}
	exec(`INSERT INTO developer_request (public_id, app_id, permission, per_minute, purpose, created_by, created_at) SELECT public_id, id, 'p', 1, 'x', created_by, created_at FROM developer_app`)
	exec(`INSERT INTO developer_grant (app_id, permission, per_minute, granted_at) SELECT id, 'p', 1, created_at FROM developer_app`)
	exec(`INSERT INTO developer_token (token_hash, secret_id, scope, expires_at) SELECT public_id, id, 'p', created_at FROM developer_secret`)
	exec(`INSERT INTO developer_usage (client_id, permission, day, requests, refused) SELECT client_id, 'p', '2026-12-28', 1, 1 FROM developer_client`)
	exec(`INSERT INTO developer_webhook (public_id, client_id, url, types, secret, state, off_why, due_at, created_at)
		SELECT client_id, client_id, 'https://a.test/', '', 'x', 'off', 'new', ?, ? FROM developer_client`, now, now)
	// Both were told that an API ends.
	exec(`INSERT INTO api_ending (api, version, deprecated_at, ends_at, instead, page) VALUES ('hiscores', 1, ?, ?, 'x', 'x')`, now, now)
	for _, who := range []int64{id, other} {
		exec(`INSERT INTO api_ending_told (api, version, account_id, ends_at, notice) VALUES ('hiscores', 1, ?, ?, 0)`, who, now)
	}
	// What they let an app of the shared team see, and somebody else did.
	exec(`INSERT INTO developer_redirect (public_id, client_id, uri, created_at) SELECT client_id, client_id, 'https://a.test/', ? FROM developer_client`, now)
	for _, who := range []int64{id, other} {
		exec(`INSERT INTO player_consent (client_id, account_id, player_id, scope, granted_at, last_used_at) VALUES ('client-1', ?, ?, 's', ?, ?)`, who, fmt.Sprint(who), now, now)
	}
	exec(`INSERT INTO player_consent_code (code_hash, consent_id, redirect_uri, scope, code_challenge, expires_at) SELECT player_id, id, 'r', 's', '', granted_at FROM player_consent`)
	exec(`INSERT INTO player_consent_token (token_hash, consent_id, code_hash, scope, created_at) SELECT player_id, id, player_id, 's', granted_at FROM player_consent`)
	exec(`INSERT INTO developer_token (token_hash, secret_id, scope, expires_at, consent_token_id)
		SELECT 'consent-' || t.token_hash, s.id, 's', t.created_at, t.id FROM player_consent_token t, developer_secret s WHERE s.client_id = 'client-1'`)
	exec(`INSERT INTO developer_invitation (public_id, team_id, token_hash, role, created_by, created_at, expires_at) VALUES ('i1', 7002, 'i1', 'lead', ?, ?, ?)`, id, now, now)

	// Asked for with the wrong password, nothing happens.
	resp := postForm(t, client, srv.URL+"/settings/delete", deletionForm(raw, url.Values{"current": {"wrong-one"}}))
	if body := readBody(t, resp); !strings.Contains(body, currentPasswordWrongMsg) {
		t.Fatalf("wrong password: %q", body)
	}
	if due, _ := s.DeletionDue(ctx, id); !due.IsZero() {
		t.Fatal("the wrong password scheduled a deletion")
	}

	resp = postForm(t, client, srv.URL+"/settings/delete", deletionForm(raw, url.Values{"current": {"hunter22!"}, "code": {"123456"}}))
	if err := s.PutMailCode(ctx, id, "123456", now.Add(24*365*time.Hour)); err != nil {
		t.Fatal(err)
	}
	wantDue := clock.Add(30 * 24 * time.Hour)
	date := deletionDate(wantDue)
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, date) || strings.Contains(body, `action="/settings/delete"`) {
		t.Fatalf("request: %d %q", resp.StatusCode, body)
	}
	p.mailWG.Wait()
	if m := mailer.last(t); mailer.count() != 1 || m.To != "a@example.com" || !strings.Contains(m.Body, date) || !strings.Contains(m.Body, "/forgot-password") {
		t.Fatalf("mail: %+v", mailer.all())
	}
	resp, _ = client.Get(srv.URL + "/dashboard")
	if body := readBody(t, resp); !strings.Contains(body, date) || !strings.Contains(body, `action="/settings/delete/cancel"`) {
		t.Fatalf("the dashboard does not say it: %q", body)
	}

	// Until then: nothing, but for one reminder.
	for _, step := range []struct {
		left  time.Duration
		mails int
	}{{4 * 24 * time.Hour, 1}, {2 * 24 * time.Hour, 2}, {time.Minute, 2}} {
		clock = wantDue.Add(-step.left)
		p.runDeletions(ctx)
		if n := mailer.count(); n != step.mails {
			t.Fatalf("%v before the end: %d mails, want %d", step.left, n, step.mails)
		}
		if _, err := s.AccountByID(ctx, id); err != nil {
			t.Fatalf("%v before the end: %v", step.left, err)
		}
	}

	publicID := func() (out string) {
		t.Helper()
		if err := s.db.QueryRowContext(ctx, `SELECT public_id FROM account WHERE username = 'zezima'`).Scan(&out); err != nil || out == "" {
			t.Fatalf("public id %q: %v", out, err)
		}
		return out
	}
	idBefore := publicID()

	clock = wantDue
	p.runDeletions(ctx)
	p.mailWG.Wait()
	if m := mailer.last(t); mailer.count() != 3 || m.To != "a@example.com" || !strings.Contains(m.Subject, "was deleted") {
		t.Fatalf("last mail: %+v", m)
	}

	left := everyValue(t, s.db)
	for _, gone := range []string{"a@example.com", discordID, "BobOnDiscord", address, network} {
		for _, v := range left {
			if strings.Contains(v, gone) {
				t.Errorf("%s is still there: %s", gone, v)
			}
		}
	}
	for _, v := range left {
		// Nothing but the marked game rows goes by the old ids any more. The
		// audit log's entries about the account keep saying which one.
		if (strings.HasPrefix(v, "portal_") || strings.HasPrefix(v, "api_")) && strings.Contains(v, "account_id=") && strings.HasSuffix(v, fmt.Sprintf("account_id=%d", id)) {
			t.Errorf("a row of the deleted account: %s", v)
		}
		if strings.HasPrefix(v, "developer_") {
			for _, col := range []string{"account_id", "created_by"} {
				if strings.HasSuffix(v, fmt.Sprintf("%s=%d", col, id)) {
					t.Errorf("a row of the deleted account: %s", v)
				}
			}
		}
	}
	// The team with others in it keeps its software; the one of their own
	// is gone with everything in it.
	for _, table := range []string{"developer_team", "developer_member", "developer_app", "developer_client", "developer_secret",
		"developer_request", "developer_grant", "developer_usage", "developer_redirect", "developer_webhook", "player_consent", "player_consent_code", "player_consent_token", "api_ending_told"} {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: %d rows, want the one of the team that stays (%v)", table, n, err)
		}
	}
	// Of the two apps' tokens the one of the team that stays, and of the two
	// players' the other player's.
	var tokens int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM developer_token`).Scan(&tokens); err != nil || tokens != 2 {
		t.Errorf("developer_token: %d rows, want 2 (%v)", tokens, err)
	}
	for _, table := range []string{"session", "account_login", "hiscore", "hiscore_large", "experience_hour", "feed_event"} {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: %d rows, want the other player's one (%v)", table, n, err)
		}
	}
	for _, table := range []string{"friendlist", "ignorelist"} {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d rows, want none (%v)", table, n, err)
		}
	}

	// The event feed is to say that each of the two is gone, within three
	// days, and not of both at once.
	var due []time.Time
	rows, err := s.db.QueryContext(ctx, `SELECT f.due_at FROM feed_farewell f JOIN account a ON a.id = f.account_id WHERE a.username IN ('zezima', 'banned_one')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var at time.Time
		if err := rows.Scan(&at); err != nil {
			t.Fatal(err)
		}
		if at.Before(clock.Add(-time.Second)) || at.After(clock.Add(72*time.Hour)) {
			t.Errorf("announced at %v, deleted at %v", at, clock)
		}
		due = append(due, at)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(due) != 2 || due[0].Equal(due[1]) {
		t.Errorf("announced at %v, want two times of their own", due)
	}

	// What stays: the names, the ban, and the audit log's bare entries.
	if _, err := s.CreateCharacter(ctx, other, "zezima", 5); err != ErrNameTaken {
		t.Errorf("the name of a deleted character: %v, want %v", err, ErrNameTaken)
	}
	var until, deletedAt time.Time
	if err := s.db.QueryRowContext(ctx, `SELECT banned_until, deleted_at FROM account WHERE username = 'banned_one'`).Scan(&until, &deletedAt); err != nil || !until.Equal(banUntil) {
		t.Errorf("the ban: %v %v %v", until, deletedAt, err)
	}
	var level int
	if err := s.db.QueryRowContext(ctx, `SELECT staff_mod_level FROM account WHERE username = 'zezima'`).Scan(&level); err != nil || level != 0 {
		t.Errorf("staff level of a deleted character: %d %v", level, err)
	}
	// The id other software knows a deleted character by stays theirs: it is
	// how that software can be told, and nobody else is given it.
	if got := publicID(); got != idBefore {
		t.Errorf("public id after the deletion: %s, was %s", got, idBefore)
	}
	if a := auditActions(t, s, "character.ban"); len(a) != 1 || a[0].Details == "" {
		t.Errorf("the ban's audit row: %+v", a)
	}
	if a := auditActions(t, s, "identity.link"); len(a) != 1 || a[0].Details != "" || a[0].Actor.Valid {
		t.Errorf("an old audit row about the account: %+v", a)
	}
	if a := auditActions(t, s, "account.delete"); len(a) != 1 || a[0].Target != accountTarget(id) {
		t.Errorf("the deletion's audit row: %+v", a)
	}

	// The Discord user cannot vouch for another account until an admin says so.
	if err := s.LinkIdentity(ctx, other, "discord", discordID, "x"); err != ErrIdentityBurned {
		t.Errorf("linking the used-up identity: %v, want %v", err, ErrIdentityBurned)
	}
	if err := s.LinkIdentity(ctx, other, "elsewhere", discordID, "x"); err != nil {
		t.Errorf("the same id at another provider: %v", err)
	}
	if err := s.ReleaseIdentity(ctx, "discord", discordID); err != nil {
		t.Errorf("release: %v", err)
	}
	if err := s.LinkIdentity(ctx, other, "discord", discordID, "x"); err != nil {
		t.Errorf("after the release: %v", err)
	}
	// The address can register again.
	if _, err := s.CreateAccount(ctx, "a@example.com", "x"); err != nil {
		t.Errorf("registering again: %v", err)
	}
}

func scheduled(t *testing.T, p *portal, id int64) time.Time {
	t.Helper()
	acct, err := p.store.AccountByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	due, err := p.scheduleDeletion(t.Context(), acct)
	if err != nil || due.IsZero() {
		t.Fatalf("schedule: %v %v", due, err)
	}
	p.mailWG.Wait()
	return due
}

func TestAccountDeletion_TakenBack(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	clock := time.Now()
	p.now = func() time.Time { return clock }

	// A second request does not move the date.
	due := scheduled(t, p, id)
	clock = clock.Add(5 * 24 * time.Hour)
	if again := scheduled(t, p, id); !again.Equal(due) {
		t.Errorf("asked twice: %v, want %v", again, due)
	}
	resp := postForm(t, client, srv.URL+"/settings/delete/cancel", deletionForm(raw, nil))
	if body := readBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, "will not be deleted") || !strings.Contains(body, `action="/settings/delete"`) {
		t.Fatalf("cancel: %d %q", resp.StatusCode, body)
	}
	if a := auditActions(t, s, "account.delete_cancel"); len(a) != 1 || a[0].Actor.Int64 != id {
		t.Errorf("audit: %+v", a)
	}

	// So does resetting the password, which is what an owner does who did
	// not ask for it.
	scheduled(t, p, id)
	token, _ := NewRawToken()
	if err := s.CreateToken(t.Context(), id, TokenPurposeResetPassword, HashToken(token), time.Hour); err != nil {
		t.Fatal(err)
	}
	_, anon := portalClient(t, p)
	resp = postForm(t, anon, srv.URL+"/reset-password", url.Values{"token": {token}, "password": {"plinth-otter-9"}, "password2": {"plinth-otter-9"}})
	resp.Body.Close()
	if to := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || !strings.Contains(to, "deleted") {
		t.Errorf("reset: %d %q", resp.StatusCode, to)
	}
	clock = clock.Add(365 * 24 * time.Hour)
	p.runDeletions(t.Context())
	if _, err := s.AccountByID(t.Context(), id); err != nil {
		t.Errorf("deleted although it was taken back: %v", err)
	}
	// DeleteAccount itself goes by the request, not by its caller.
	if deleted, err := s.DeleteAccount(t.Context(), id, clock); deleted || err != nil {
		t.Errorf("without a request: %v %v", deleted, err)
	}
}

// With two-factor login the password is not enough.
func TestAccountDeletion_AsksForTheSecondFactor(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	f := enableTwoFactor(t, p, s, id)
	for _, tc := range []struct {
		code string
		want bool
	}{{"", false}, {wrongCode(f.code()), false}, {f.code(), true}} {
		resp := postForm(t, client, srv.URL+"/settings/delete", deletionForm(raw, url.Values{"current": {"hunter22!"}, "code": {tc.code}}))
		resp.Body.Close()
		if due, _ := s.DeletionDue(t.Context(), id); !due.IsZero() != tc.want {
			t.Errorf("code %q: due %v, want scheduled=%v", tc.code, due, tc.want)
		}
	}
}

// An account is not deleted from under a character that is in the game: it is
// closed, its characters are asked to leave, and the next round deletes it. A
// mark left by a crashed world does not keep it for ever.
func TestAccountDeletion_WaitsForTheGame(t *testing.T) {
	for _, leaves := range []bool{true, false} {
		t.Run(fmt.Sprintf("leaves=%v", leaves), func(t *testing.T) {
			p, s := newTestPortal(t)
			relay := &fakeRelay{}
			p.games = newTestGameSessions(t, s, relay)
			clock := time.Now()
			p.now = func() time.Time { return clock }
			id := seedVerifiedAccountWithCharacter(t, s, "a@example.com", "zezima")
			putInGame(t, s, "zezima", "main", 7)
			clock = scheduled(t, p, id)
			p.runDeletions(t.Context())
			acct, err := s.AccountByID(t.Context(), id)
			if err != nil || acct.Status != StatusDisabled {
				t.Fatalf("while in the game: %+v %v, want closed and still there", acct, err)
			}
			eventually(t, "the character is asked to leave", func() bool { return slices.Contains(relay.kicked(), "7:zezima") })
			if leaves {
				if _, err := s.db.ExecContext(t.Context(), `UPDATE account_login SET logged_in = 0`); err != nil {
					t.Fatal(err)
				}
				clock = clock.Add(time.Hour)
			} else {
				clock = clock.Add(deletionKickFor)
			}
			p.runDeletions(t.Context())
			if _, err := s.AccountByID(t.Context(), id); err != ErrNotFound {
				t.Errorf("afterwards: %v, want it gone", err)
			}
		})
	}
}

// For an owner who cannot log in, an admin does it.
func TestAccountDeletion_ByAnAdmin(t *testing.T) {
	p, s, srv, client, raw := adminPortal(t)
	id := seedVerifiedAccountWithCharacter(t, s, "player@example.com", "zezima")
	page := fmt.Sprintf("%s/admin/accounts/%d", srv.URL, id)
	for _, tc := range []struct {
		action string
		want   bool
	}{{"/delete", true}, {"/delete/cancel", false}} {
		resp := postForm(t, client, page+tc.action, deletionForm(raw, nil))
		resp.Body.Close()
		due, _ := s.DeletionDue(t.Context(), id)
		if !due.IsZero() != tc.want {
			t.Errorf("%s: due %v, want scheduled=%v", tc.action, due, tc.want)
		}
		resp, _ = client.Get(page)
		if body := readBody(t, resp); strings.Contains(body, "This account will be deleted on") != tc.want {
			t.Errorf("%s: the page: %q", tc.action, body)
		}
	}
	p.mailWG.Wait()
	if m := p.mailer.(*recordingMailer).last(t); m.To != "player@example.com" {
		t.Errorf("the owner was not told: %+v", m)
	}
}

// Switched off, there is no form and no way around that.
func TestAccountDeletion_Off(t *testing.T) {
	p, s, srv, client, id, raw := authedPortal(t)
	p.cfg.Deletion.Wait = 0
	resp, _ := client.Get(srv.URL + "/settings/password")
	if body := readBody(t, resp); strings.Contains(body, "/settings/delete") {
		t.Error("the form is offered")
	}
	resp = postForm(t, client, srv.URL+"/settings/delete", deletionForm(raw, url.Values{"current": {"hunter22!"}}))
	resp.Body.Close()
	if due, _ := s.DeletionDue(t.Context(), id); resp.StatusCode != http.StatusNotFound || !due.IsZero() {
		t.Errorf("%d, due %v", resp.StatusCode, due)
	}
}

func TestDeletionConfig(t *testing.T) {
	for _, tc := range []struct {
		wait  time.Duration
		ok    bool
		words string
	}{
		{0, true, ""}, {24 * time.Hour, true, "one day"}, {36 * time.Hour, true, "36 hours"},
		{720 * time.Hour, true, "30 days"}, {30 * time.Hour / 24, false, ""}, {-time.Hour, false, ""},
	} {
		c := DeletionConfig{Wait: tc.wait}
		if err := c.validate(); (err == nil) != tc.ok {
			t.Errorf("%v: %v, want ok=%v", tc.wait, err, tc.ok)
		} else if got := inWords(c.Wait); tc.ok && got != tc.words {
			t.Errorf("%v: %q, want %q", tc.wait, got, tc.words)
		}
	}
}
