package account

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// The leads of the teams that use an API are told that it ends, once at each
// step.
func TestEndings_Mail(t *testing.T) {
	p, s := newTestPortal(t)
	ctx, mails := t.Context(), p.mailer.(*recordingMailer)
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return now }
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, s.db.Rebind(query), args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO developer_team (id, public_id, name, created_at) VALUES (1, 't', 'Team', ?)`, now)
	for i, who := range []struct{ email, role string }{{"lead@example.com", "lead"}, {"member@example.com", "member"}} {
		id, err := s.CreateAccount(ctx, who.email, "$argon2id$placeholder")
		if err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE portal_account SET email_verified = 1 WHERE id = ?`, id)
		exec(`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) VALUES (?, 1, ?, ?, ?)`, who.email, id, who.role, now)
		exec(`INSERT INTO developer_app (id, public_id, team_id, name, created_at) VALUES (?, ?, 1, ?, ?)`, i+1, who.email, []string{"Rank Bot", "Clan Page"}[i], now)
		exec(`INSERT INTO developer_grant (app_id, permission, per_minute, granted_at) VALUES (?, ?, 5, ?)`, i+1, apiaccess.HiscoresRead, now)
	}
	ends := time.Date(2027, 3, 29, 0, 0, 0, 0, time.UTC)
	exec(`INSERT INTO api_ending (api, version, deprecated_at, ends_at, instead, page) VALUES ('hiscores', 1, ?, ?, 'Use version 2.', 'https://dev.example.com/apis/hiscores')`, now, ends)

	sent := 0
	round := func(at time.Time, subject string, says ...string) {
		t.Helper()
		now = at
		for range 2 {
			p.tellOfEndings(ctx)
		}
		all := mails.all()[sent:]
		sent += len(all)
		if subject == "" {
			if len(all) != 0 {
				t.Errorf("%v: %+v", at, all)
			}
			return
		}
		if len(all) != 1 || all[0].To != "lead@example.com" || all[0].Subject != subject {
			t.Fatalf("%v: %+v, want %q to the lead", at, all, subject)
		}
		for _, want := range append(says, "Use version 2.\r\n", "- Clan Page\r\n- Rank Bot\r\n", "More about it: https://dev.example.com/apis/hiscores\r\n") {
			if !strings.Contains(all[0].Body, want) {
				t.Errorf("%v: no %q in %s", at, want, all[0].Body)
			}
		}
		if strings.Contains(strings.ReplaceAll(all[0].Body, "\r\n", ""), "\n") {
			t.Errorf("a line that ends as none in a mail does: %q", all[0].Body)
		}
	}
	round(now, "Hiscores API: version 1 ends on 29 March 2027", "Version 1 of the Hiscores API ends on 29 March 2027. Until then it works as it does now")
	round(ends.AddDate(0, 0, -31), "")
	round(ends.AddDate(0, 0, -30), "Hiscores API: version 1 ends on 29 March 2027")

	// The mail server is away: it is tried again.
	p.mailer = failingMailer{}
	now = ends.AddDate(0, 0, -7)
	p.tellOfEndings(ctx)
	p.mailer = mails
	round(now.Add(time.Hour), "Hiscores API: version 1 ends on 29 March 2027")

	round(ends, "Hiscores API: version 1 has ended", "Version 1 of the Hiscores API ended on 29 March 2027. Every request to it is answered with an error (410) now.")
	exec(`UPDATE api_ending SET ends_at = ?`, ends.AddDate(0, 1, 0))
	round(ends.Add(time.Hour), "Hiscores API: version 1 now ends on 29 April 2027", "Version 1 of the Hiscores API now ends on 29 April 2027. We told you of another day before.")

	// Several account services on one database send one mail between them.
	exec(`UPDATE api_ending SET ends_at = ?`, ends.AddDate(0, 1, 1))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { p.tellOfEndings(ctx) })
	}
	wg.Wait()
	if sent++; mails.count() != sent {
		t.Errorf("%d mails, want %d", mails.count(), sent)
	}

	// Nothing is said to nobody, and a server that stops leaves it for later.
	exec(`UPDATE api_ending SET ends_at = ?`, ends.AddDate(0, 2, 0))
	stopped, stop := context.WithCancel(ctx)
	stop()
	p.tellOfEndings(stopped)
	if mails.count() != sent {
		t.Error("a server that has stopped sends mail")
	}
}

type failingMailer struct{}

func (failingMailer) Send(context.Context, string, string, string) error {
	return errors.New("no mail server")
}
