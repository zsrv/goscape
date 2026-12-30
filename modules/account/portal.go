package account

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/zsrv/goscape/pkg/clientip"
	"github.com/zsrv/goscape/pkg/ratelimit"
)

//go:embed templates static
var assetsFS embed.FS

// maxFormBody bounds request bodies: the largest legitimate form is a
// few hundred bytes; 64 KiB leaves room without letting a client park a
// multi-megabyte body in memory (SEC1 M-8).
const maxFormBody = 64 << 10

// portal is the SSR web application. Handlers hang off this struct and
// are registered in routes(); later tasks add session middleware and
// the remaining page handlers in sibling files.
type portal struct {
	cfg      Config
	store    *Store
	mailer   Mailer
	log      *slog.Logger
	pages    map[string]*template.Template
	rl       *ratelimit.Limiter
	guard    *loginGuard    // the per-account limit on password guessing; see throttle.go
	gate     *addressGate   // the networks game logins are approved for; see gameaddress.go
	games    *gameSessions  // logs an account's characters out of the game; nil when not wired
	ghosts   *ghostThrottle // the same limit for addresses that have no account
	dummyPHC string         // anti-enumeration timing pad; see handleLogin
	mailWG   sync.WaitGroup // tracks fire-and-forget outbound-mail goroutines so tests and shutdown can wait for them
	disc     *discordClient
	oidc     *oidcProvider // nil without account.oidc.clients; see oidc.go

	trustedProxies []netip.Prefix // from cfg.TrustedProxies; see clientip.From

	box *secretBox       // authenticator secrets at rest; see totp.go
	now func() time.Time // the clock codes are checked against (tests move it)
}

type pageData struct {
	Account *PortalAccount // nil when unauthenticated
	CSRF    string         // per-session CSRF token, "" when no session
	Msg     string         // flash message from ?msg= query param
	// ReturnTo is the request's returnTo when it is somewhere the portal
	// sends people (see returnTarget), "" otherwise: the login pages carry
	// it from one step to the next.
	ReturnTo string
	Data     any // page-specific payload
}

func newPortal(cfg Config, store *Store, mailer Mailer, log *slog.Logger) (*portal, error) {
	pageFiles, err := fs.Glob(assetsFS, "templates/pages/*.html")
	if err != nil {
		return nil, fmt.Errorf("glob pages: %w", err)
	}
	pages := make(map[string]*template.Template, len(pageFiles))
	for _, f := range pageFiles {
		t, err := template.ParseFS(assetsFS, "templates/base.html", f)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f, err)
		}
		pages[path.Base(f)] = t
	}
	// Precompute a dummy password hash once, using the same Argon2 params
	// as real account hashes, so the unknown-email login path can burn an
	// equivalent amount of CPU time to the wrong-password path (anti
	// account-enumeration timing pad; see handleLogin).
	dummy, err := HashPassword("goscape-dummy-timing-pad", cfg.Argon2)
	if err != nil {
		return nil, fmt.Errorf("dummy hash: %w", err)
	}
	trusted, err := clientip.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return nil, fmt.Errorf("account: %w", err)
	}
	box, err := newSecretBox(cfg.TwoFactor.EncryptionKey)
	if err != nil {
		return nil, err
	}
	oidc, err := newOIDCProvider(cfg)
	if err != nil {
		return nil, err
	}
	p := &portal{
		cfg: cfg, store: store, mailer: mailer, log: log,
		pages:          pages,
		rl:             ratelimit.New(),
		guard:          newLoginGuard(cfg, store, log),
		gate:           newAddressGate(cfg, store, log),
		ghosts:         newGhostThrottle(),
		dummyPHC:       dummy,
		disc:           newDiscordClient(cfg.Providers.Discord),
		oidc:           oidc,
		trustedProxies: trusted,
		box:            box,
		now:            time.Now,
	}
	p.guard.onLock = p.notifyLoginLock
	p.guard.onNewPlace = p.notifyNewPlace
	p.gate.notify = p.notifyLoginApproval
	return p, nil
}

// render executes a page template inside base.html. Errors after the
// header is written are unrecoverable, so pages render to a buffer
// first.
func (p *portal) render(w http.ResponseWriter, r *http.Request, page string, data any) {
	pd := pageData{Account: ctxAccount(r), Msg: r.URL.Query().Get("msg"), Data: data, ReturnTo: p.returnTarget(r.FormValue("returnTo"))}
	if c, err := r.Cookie(sessionCookieName); err == nil && pd.Account != nil {
		pd.CSRF = csrfToken(c.Value)
	} else {
		pd.CSRF = p.ensureCSRFCookie(w, r)
	}
	tmpl, ok := p.pages[page]
	if !ok {
		p.log.Error("unknown page template", slog.String("page", page))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "base", pd); err != nil {
		p.log.Error("render failed", slog.String("page", page), slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}

// secureHeaders adds the defensive response headers to every reply and
// caps the request body. HSTS is sent only when public_url is https —
// the same rule that makes the cookies Secure — so an http-only dev
// deployment does not pin browsers to TLS it cannot serve.
func (p *portal) secureHeaders(next http.Handler) http.Handler {
	csp := p.contentSecurityPolicy()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		https := strings.HasPrefix(p.cfg.PublicURL, "https://")
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if https {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if err := r.ParseForm(); err != nil {
				if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
					http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (p *portal) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle("GET /static/", http.FileServerFS(assetsFS))
	mux.HandleFunc("GET /api/v1/session", p.public(p.handleAPISession))
	mux.HandleFunc("OPTIONS /api/v1/session", p.handleAPISessionPreflight)
	mux.HandleFunc("GET /api/v1/openapi.yaml", p.handleAPIOpenAPI)
	p.oidcRoutes(mux)
	mux.HandleFunc("GET /{$}", p.public(p.handleHome))
	mux.HandleFunc("GET /register", p.public(p.handleRegisterForm))
	mux.HandleFunc("POST /register", p.publicForm(p.handleRegister))
	mux.HandleFunc("GET /login", p.public(p.handleLoginForm))
	mux.HandleFunc("POST /login", p.publicForm(p.handleLogin))
	mux.HandleFunc("POST /logout", p.authed(p.handleLogout))
	mux.HandleFunc("GET /verify-email", p.public(p.handleVerifyEmailForm))
	mux.HandleFunc("POST /verify-email", p.publicForm(p.handleVerifyEmail))
	mux.HandleFunc("POST /resend-verification", p.authed(p.handleResendVerification))
	mux.HandleFunc("GET /verify-email/resend", p.public(p.handleResendForm))
	mux.HandleFunc("POST /verify-email/resend", p.publicForm(p.handleResendPublic))
	mux.HandleFunc("GET /forgot-password", p.public(p.handleForgotForm))
	mux.HandleFunc("POST /forgot-password", p.publicForm(p.handleForgot))
	mux.HandleFunc("GET /reset-password", p.public(p.handleResetForm))
	mux.HandleFunc("POST /reset-password", p.publicForm(p.handleReset))
	mux.HandleFunc("GET /link/discord", p.authed(p.handleLinkDiscord))
	mux.HandleFunc("GET /oauth/discord/callback", p.authed(p.handleDiscordCallback))
	mux.HandleFunc("GET /dashboard", p.authed(p.handleDashboard))
	mux.HandleFunc("POST /game-logins/approve", p.authed(p.handleGameLoginApprove))
	mux.HandleFunc("POST /game-logins/refuse", p.authed(p.handleGameLoginRefuse))
	mux.HandleFunc("POST /game-logins/forget", p.authed(p.handleGameLoginForget))
	mux.HandleFunc("GET /approve-login", p.public(p.handleApproveLoginForm))
	mux.HandleFunc("POST /approve-login", p.publicForm(p.handleApproveLogin))
	mux.HandleFunc("GET /characters/new", p.authed(p.handleCharacterForm))
	mux.HandleFunc("POST /characters/new", p.authed(p.handleCharacterCreate))
	mux.HandleFunc("GET /settings/password", p.authed(p.handleSettingsForm))
	mux.HandleFunc("POST /settings/password", p.authed(p.handleSettingsPassword))
	// Changing the account's address: asked for here, carried out by the
	// link mailed to the new address (handlers_email.go).
	mux.HandleFunc("POST /settings/email", p.authed(p.handleSettingsEmail))
	mux.HandleFunc("POST /settings/email/cancel", p.authed(p.handleSettingsEmailCancel))
	mux.HandleFunc("POST /settings/name", p.authed(p.handleSettingsName))
	mux.HandleFunc("POST /settings/rename", p.authed(p.handleSettingsRename))
	mux.HandleFunc("POST /settings/feed", p.authed(p.handleSettingsFeed))
	mux.HandleFunc("POST /settings/sessions/end", p.authed(p.handleSessionEnd))
	mux.HandleFunc("POST /settings/sessions/end-others", p.authed(p.handleSessionEndOthers))
	mux.HandleFunc("POST /settings/sessions/end-all", p.authed(p.handleSessionEndAll))
	mux.HandleFunc("POST /settings/delete", p.authed(p.handleSettingsDelete))
	mux.HandleFunc("POST /settings/delete/cancel", p.authed(p.handleSettingsDeleteCancel))
	mux.HandleFunc("GET /confirm-email", p.public(p.handleConfirmEmailForm))
	mux.HandleFunc("POST /confirm-email", p.publicForm(p.handleConfirmEmail))
	mux.HandleFunc("GET /login/2fa", p.public(p.handleLogin2FAForm))
	mux.HandleFunc("POST /login/2fa", p.publicForm(p.handleLogin2FA))
	mux.HandleFunc("POST /login/2fa/resend", p.publicForm(p.handleLogin2FAResend))
	mux.HandleFunc("GET /settings/2fa", p.authed(p.handleTwoFactorPage))
	mux.HandleFunc("POST /settings/2fa/setup", p.authed(p.handleTwoFactorSetup))
	mux.HandleFunc("POST /settings/2fa/enable", p.authed(p.handleTwoFactorEnable))
	mux.HandleFunc("POST /settings/2fa/disable", p.authed(p.handleTwoFactorDisable))
	mux.HandleFunc("POST /settings/2fa/recovery-codes", p.authed(p.handleTwoFactorRecoveryCodes))
	mux.HandleFunc("POST /settings/2fa/mail/code", p.authed(p.handleMailStepCode))
	mux.HandleFunc("POST /settings/2fa/mail/enable", p.authed(p.handleMailStepEnable))
	mux.HandleFunc("POST /settings/code", p.authed(p.handleSettingsCode))
	mux.HandleFunc("GET /admin", p.admin(p.handleAdminSearch))
	mux.HandleFunc("GET /admin/accounts/{id}", p.admin(p.handleAdminAccount))
	mux.HandleFunc("GET /admin/audit", p.admin(p.handleAdminAudit))
	mux.HandleFunc("POST /admin/accounts/{id}/group", p.admin(p.adminAction("group.set",
		func(r *http.Request, target *PortalAccount) (string, error) {
			group := r.FormValue("group")
			if group != GroupManuallyApproved && group != GroupAdmin {
				return "", fmt.Errorf("unknown group %q", group)
			}
			member := r.FormValue("member") == "on"
			admin := ctxAccount(r)
			if member {
				return group + "=true", p.store.AddGroupMember(r.Context(), group, target.ID, admin.ID)
			}
			return group + "=false", p.store.RemoveGroupMember(r.Context(), group, target.ID)
		})))
	mux.HandleFunc("POST /admin/accounts/{id}/status", p.admin(p.adminAction("account.status",
		func(r *http.Request, target *PortalAccount) (string, error) {
			status := r.FormValue("status")
			if err := p.store.SetAccountStatus(r.Context(), target.ID, status); err != nil {
				return "", err
			}
			if status == StatusDisabled {
				// Best-effort sweep, non-fatal: the status write already
				// committed, so failing the action here would skip the
				// audit row for a mutation that took effect. The portal
				// middleware drops non-active accounts' sessions on their
				// next request anyway (same rationale as the gRPC
				// SetAccountStatus path).
				if err := p.store.DeleteAccountSessions(r.Context(), target.ID); err != nil {
					p.log.Warn("session sweep after disable failed", slog.Any("err", err))
				}
				// Its characters leave the game as well.
				p.games.end(target.ID, "account disabled")
			}
			return status, nil
		})))
	mux.HandleFunc("POST /admin/accounts/{id}/unlink", p.admin(p.adminAction("identity.unlink",
		func(r *http.Request, target *PortalAccount) (string, error) {
			provider := r.FormValue("provider")
			return provider, p.store.RevokeIdentity(r.Context(), target.ID, provider)
		})))
	mux.HandleFunc("POST /admin/accounts/{id}/release", p.admin(p.adminAction("identity.release",
		func(r *http.Request, target *PortalAccount) (string, error) {
			provider, uid := r.FormValue("provider"), r.FormValue("provider_user_id")
			// Verify the identity actually belongs to the {id} target before
			// releasing it: without this check an admin on account A's detail
			// page could pass a (provider, provider_user_id) pair belonging to
			// account B, and the audit row (target=account:A) would misattribute
			// the release of B's identity to A's page.
			identity, err := p.store.IdentityByProviderUser(r.Context(), provider, uid)
			if errors.Is(err, ErrNotFound) {
				return "", fmt.Errorf("no such identity")
			}
			if err != nil {
				return "", err
			}
			if identity.AccountID != target.ID {
				return "", fmt.Errorf("identity belongs to a different account")
			}
			return provider + ":" + uid, p.store.ReleaseIdentity(r.Context(), provider, uid)
		})))
	// The way back in for a player who lost the authenticator and the
	// recovery codes. The account's sessions end with it.
	mux.HandleFunc("POST /admin/accounts/{id}/reset-2fa", p.admin(p.adminAction("account.2fa_reset",
		func(r *http.Request, target *PortalAccount) (string, error) {
			if err := p.store.DeleteTwoFactor(r.Context(), target.ID); err != nil {
				return "", err
			}
			p.endStaff(r.Context(), target.ID)
			p.tellOwner(r, target, "Two-factor login was turned off for your account.")
			return "", p.store.DeleteAccountSessions(r.Context(), target.ID)
		})))
	mux.HandleFunc("POST /admin/accounts/{id}/rename", p.admin(p.adminAction("character.rename", p.adminRename)))
	// For an owner who cannot log in to do it: the same wait, the same mails.
	mux.HandleFunc("POST /admin/accounts/{id}/delete", p.admin(p.adminAction("account.delete_request",
		func(r *http.Request, target *PortalAccount) (string, error) {
			_, err := p.scheduleDeletion(r.Context(), target)
			return "by an admin", err
		})))
	mux.HandleFunc("POST /admin/accounts/{id}/delete/cancel", p.admin(p.adminAction("account.delete_cancel",
		func(r *http.Request, target *PortalAccount) (string, error) {
			_, err := p.store.CancelDeletion(r.Context(), target.ID)
			return "by an admin", err
		})))
	mux.HandleFunc("POST /admin/accounts/{id}/resend-verification", p.admin(p.adminAction("account.resend_verification",
		func(r *http.Request, target *PortalAccount) (string, error) {
			return "", p.sendVerificationEmail(r.Context(), target)
		})))
	mux.HandleFunc("POST /admin/accounts/{id}/send-reset", p.admin(p.adminAction("account.reset_password",
		func(r *http.Request, target *PortalAccount) (string, error) {
			return "reset link mailed", p.sendResetEmail(r.Context(), target)
		})))
	return p.secureHeaders(mux)
}

func (p *portal) handleHome(w http.ResponseWriter, r *http.Request) {
	p.render(w, r, "home.html", nil)
}
