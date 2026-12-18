package account

import (
	"errors"
	"testing"
	"time"
)

func TestStore_TwoFactorLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	id, err := s.CreateAccount(ctx, "a@example.com", "phc")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.TwoFactor(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no row yet: %v", err)
	}
	if on, err := s.TwoFactorEnabled(ctx, id); err != nil || on {
		t.Fatalf("enabled with no row: %v %v", on, err)
	}
	if err := s.EnableTwoFactor(ctx, id, 10, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("enable with nothing pending: %v", err)
	}

	// A pending secret does nothing at login, and a second setup replaces it.
	if err := s.SetPendingTwoFactor(ctx, id, "FIRST"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPendingTwoFactor(ctx, id, "SECOND"); err != nil {
		t.Fatal(err)
	}
	tf, err := s.TwoFactor(ctx, id)
	if err != nil || tf.Secret != "SECOND" || tf.Enabled || tf.LastStep != 0 {
		t.Fatalf("pending row: %+v, %v", tf, err)
	}
	if on, _ := s.TwoFactorEnabled(ctx, id); on {
		t.Fatal("a pending secret counts as enabled")
	}
	if ok, _ := s.AdvanceTwoFactorStep(ctx, id, 5); ok {
		t.Fatal("a pending secret accepted a code")
	}

	if err := s.EnableTwoFactor(ctx, id, 100, []string{"h1", "h2", "h3"}); err != nil {
		t.Fatal(err)
	}
	tf, _ = s.TwoFactor(ctx, id)
	if !tf.Enabled || tf.LastStep != 100 {
		t.Fatalf("enabled row: %+v", tf)
	}
	// A secret that is in use is never replaced by a new setup.
	if err := s.SetPendingTwoFactor(ctx, id, "THIRD"); !errors.Is(err, ErrTwoFactorEnabled) {
		t.Fatalf("setup while enabled: %v", err)
	}
	if tf, _ = s.TwoFactor(ctx, id); tf.Secret != "SECOND" || !tf.Enabled {
		t.Fatalf("a refused setup changed the row: %+v", tf)
	}

	// A step is accepted once, and never an earlier one after it.
	for _, tc := range []struct {
		step int64
		want bool
	}{{100, false}, {99, false}, {101, true}, {101, false}, {100, false}, {103, true}} {
		if ok, err := s.AdvanceTwoFactorStep(ctx, id, tc.step); err != nil || ok != tc.want {
			t.Errorf("advance to %d: %v %v, want %v", tc.step, ok, err, tc.want)
		}
	}

	// Recovery codes are single-use and belong to their account.
	other, _ := s.CreateAccount(ctx, "b@example.com", "phc")
	if n, _ := s.RecoveryCodesLeft(ctx, id); n != 3 {
		t.Fatalf("codes left: %d", n)
	}
	if ok, _ := s.ConsumeRecoveryCode(ctx, other, "h1"); ok {
		t.Error("another account used the code")
	}
	if ok, _ := s.ConsumeRecoveryCode(ctx, id, "h1"); !ok {
		t.Error("the code was refused")
	}
	if ok, _ := s.ConsumeRecoveryCode(ctx, id, "h1"); ok {
		t.Error("the code was accepted twice")
	}
	if ok, _ := s.ConsumeRecoveryCode(ctx, id, "nope"); ok {
		t.Error("an unknown code was accepted")
	}
	if n, _ := s.RecoveryCodesLeft(ctx, id); n != 2 {
		t.Fatalf("codes left after one use: %d", n)
	}
	if err := s.ReplaceRecoveryCodes(ctx, id, []string{"n1", "n2"}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ConsumeRecoveryCode(ctx, id, "h2"); ok {
		t.Error("an old code works after the codes were replaced")
	}
	if ok, _ := s.ConsumeRecoveryCode(ctx, id, "n1"); !ok {
		t.Error("a new code was refused")
	}

	if err := s.DeleteTwoFactor(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TwoFactor(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if n, _ := s.RecoveryCodesLeft(ctx, id); n != 0 {
		t.Fatalf("recovery codes after delete: %d", n)
	}
	if err := s.DeleteTwoFactor(ctx, id); err != nil {
		t.Fatalf("deleting nothing: %v", err)
	}
}

func TestStore_PeekToken(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	id, _ := s.CreateAccount(ctx, "a@example.com", "phc")
	if err := s.CreateToken(ctx, id, TokenPurposeLogin2FA, "live", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateToken(ctx, id, TokenPurposeLogin2FA, "old", -time.Minute); err != nil {
		t.Fatal(err)
	}
	// Peeking does not use the token up.
	for range 3 {
		if got, err := s.PeekToken(ctx, TokenPurposeLogin2FA, "live"); err != nil || got != id {
			t.Fatalf("peek: %d, %v", got, err)
		}
	}
	if _, err := s.PeekToken(ctx, TokenPurposeResetPassword, "live"); !errors.Is(err, ErrNotFound) {
		t.Errorf("another purpose: %v", err)
	}
	if _, err := s.PeekToken(ctx, TokenPurposeLogin2FA, "old"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an expired token: %v", err)
	}
	if _, err := s.ConsumeToken(ctx, TokenPurposeLogin2FA, "live"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PeekToken(ctx, TokenPurposeLogin2FA, "live"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a used token: %v", err)
	}
}

func TestStore_DeleteAccountSessionsExcept(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	cfg := SessionConfig{IdleTTL: time.Hour, AbsoluteTTL: time.Hour}
	id, _ := s.CreateAccount(ctx, "a@example.com", "phc")
	other, _ := s.CreateAccount(ctx, "b@example.com", "phc")
	for _, sess := range []struct {
		acct int64
		hash string
	}{{id, "keep"}, {id, "drop1"}, {id, "drop2"}, {other, "theirs"}} {
		if err := s.CreateSession(ctx, sess.acct, sess.hash, "", "", cfg); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteAccountSessionsExcept(ctx, id, "keep"); err != nil {
		t.Fatal(err)
	}
	for hash, want := range map[string]bool{"keep": true, "drop1": false, "drop2": false, "theirs": true} {
		_, err := s.SessionAccount(ctx, hash, cfg)
		if (err == nil) != want {
			t.Errorf("session %q: alive=%v, want %v", hash, err == nil, want)
		}
	}
}
