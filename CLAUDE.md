# CLAUDE.md

## Project Context

This is a Go rewrite of the TypeScript RuneScape server `LostCityRS/Engine-TS`. It is designed to communicate with the Java RuneScape client `LostCityRS/Client-Java`.

## Commands

```bash
make help                 # every target there is

# Run (requires a config file; see examples/)
CGO_ENABLED=0 go run -trimpath ./cmd/goscape --config.file examples/bundled/goscape.yaml

make                      # build both binaries into bin/: goscape (server) + goscape-cli (tooling)
go test ./...             # all tests; one: go test ./pkg/io/packet/... -run TestName
make test-race            # what works concurrently, with the race detector

make content              # fetch the game content this branch is made for (content.lock) into data/src
make pack                 # pack the game from data/src into data/pack

# The server's image with the game packed into it, and see that it serves
# (podman; OCI=docker for docker). A release tag publishes it to ghcr.io.
make content goscape-image image-check
make dist                 # the archives of a release

make lint                 # golangci-lint, shellcheck, actionlint, zizmor
make check-generated-files proto-lint    # protobuf: generated code up to date, rules, format
make api-lint api-breaking               # the API documents: our rules, and nothing broken
make check-notices vulncheck             # licences to pass on; known vulnerabilities the code can reach

make reference            # pack with Engine-TS (engine.lock) and run the tests that compare with it
make fuzz FUZZTIME=5m     # each fuzz target for a while
```

Workflows under `.github/workflows/` name every third-party action by full
commit hash with the version in a comment (`owner/repo@<hash> # vX.Y.Z`);
`cmd/goscape/app/workflows_guard_test.go` fails on a tag or branch reference.

The programs that the checks run (linters, buf, oasdiff, syft) are in
`tools/tools.lock`, one version each with its checksum; `tools/tool.sh <name>`
fetches and runs them, for the Makefile and for CI alike. Nothing else in a
workflow or a script downloads a program.

`cmd/goscape-cli/` is the offline tooling binary. Subcommands: `pack`/`unpack`
(game cache), `compile` (RuneScript), `rsa` (login key gen/info), `worldmap`,
`jag`, `items` and `packets` (what is in a cache and in the protocol, as JSON for
other software; what they write is what that software reads, so add to it and
change nothing), `backup` and `restore`. Run `goscape-cli <cmd> --help` for flags.

`backup` and `restore` are `pkg/backup`: the SQLite database and the saves, or with
PostgreSQL the saves alone. What must stay: the database is copied before the saves, so
that no character is in a copy without its save; a copy has its name only once it is
complete; `restore` changes nothing before it has looked at the whole copy, and refuses
while a program has the database open. A new place in which goscape keeps what cannot be
made again has to be in both.

## Configuration

Config follows a layered precedence: **defaults → config file → CLI flags**.

Example configs live in `examples/`: `examples/bundled/goscape.yaml` is a minimal
"run everything" preset; `examples/full-config-reference.yaml` documents **every**
option at its default (copy only what you override). There is no default config
path — `--config.file` is always required. Decoding is strict: an unknown key is a
fatal boot error.

The `--target` flag (or `target:` in the config file) selects which modules to run:
- `ondemand` — HTTP OnDemand server (pulls in `world`)
- `world` — TCP game server (pulls in `login`, `friends`)
- `login` — gRPC login service
- `friends` — friends server
- `account` — portal (SSR web app) + AccountService gRPC
- `hiscore` — read-only hiscores JSON API
- `feed` — the public event feed: level-ups as they happen, for other software
- `playerdata` — what a player lets other people's software see of them: their experience history
- `website` — the game's website (SSR): news, hiscores, players online
- `developer` — the developer portal (SSR): people register the software they write for the APIs
- `all` (default) — all of the above

A target pulls in its dependencies (see the module graph below), and a module runs only when it is in the target's set **and** its own `enable:` is `true` (every module defaults to `false`). So `--target=world` with `login.enable: true` also starts login (and the database migration) in-process. A world-only host that talks to a remote login/friends server via `world.login_server_address` / `world.friends_server_address` must leave `login.enable` and `friends.enable` false.

Flags about the run rather than the server, which have no key in the file: `--config.verify` checks the configuration and exits, `--config.expand-env` replaces `${VAR}` in the file with the environment variable (`$VAR` stays as it is), `--health` asks the server that runs with this configuration, at `admin.listen`, whether it is ready (exit code 0) or not (1): it is the health check of a container, whose image has no shell and no other program to ask with. An argument that is not a flag is an error.

The `database:` section selects the central database backend (`sqlite` default or `postgres` via `database.backend`; postgres enables running login and friends on different hosts against one network central DB). Every DB-using module — `login`, `friends`, `account`, `hiscore`, `feed`, `playerdata`, `website`, `developer` — is an independent client of that one DB with its own pool; the invisible `database` module is only the migration anchor.

The top-level `internal_grpc.token` is the shared secret goscape's own services present to each other over gRPC (`pkg/grpcauth`): `login` and `friends` ask every caller for it, `world` sends it to both, `login` sends it to `account`, `account` sends it to `friends` (the kick relay, `account.friends_server_addresses`), and `account` asks for it on `VerifyGameLogin` (its admin RPCs keep their own `account.admin_token`, `StaffService` its `account.staff_token`). Empty, the default, means no check — the pre-existing behaviour. It is one top-level value because it only works when every process holds the same one; `cmd/goscape/app/modules.go` copies it into each module's `Config.InternalToken` (`yaml:"-"`), so a module that gains an internal gRPC listener or dial must be added there. The gRPC health service is always exempt.

`account`, `hiscore`, `feed`, `playerdata`, `website` and `developer` are goscape extensions with no Engine-TS counterpart (outside the TS fidelity ledger). All default to `enable: false`; all but `hiscore`, `feed` and `playerdata` additionally require `public_url` when enabled (`developer` also `portal.url`), and game login only routes through it when `login.auth_mode: account` (plus `login.account_grpc_address`) is set — the default `local` mode is unchanged.

`database.postgres.query_timeout` ends a query that PostgreSQL does not answer; every pool is made by `pkg/gamedb`, which also decides what SQLite is asked for (`synchronous=NORMAL`, transactions that take their lock at the beginning). Do not open a database anywhere else.

Every check of a portal account's password — the website's login form, its "confirm with your current password" forms (`currentPassword`) and the game's `VerifyGameLogin` — goes through one gate, `modules/account/throttle.go` `loginGuard`: `begin` (may the password be looked at now?), then exactly one of `failed` / `passed`, and `seen` once a login has completed. It keeps one count of wrong passwords per account across both surfaces (`account.login_throttle`: waits from the 5th in a row, 30s doubling to 15m) and counts a network the account has logged in from apart from all others (`account.network`), so guessing from elsewhere cannot lock the owner out at home. A new place that checks an account password must go through the guard too; `VERIFY_RESULT_THROTTLED` reaches the client as `LOGIN_RESULT_RATE_LIMITED`. The statements in `store_throttle.go` are kept plain on purpose (no `CASE` over bound parameters, no `RETURNING`): they must mean the same on SQLite and PostgreSQL, and only SQLite runs in the default test suite.

A NEW portal password — registration, change, reset — goes through `portal.validPassword`, never `ValidPortalPassword` alone: besides length and characters it refuses what somebody guessing would try first (`modules/account/guessable.go`: common words however decorated, runs of keys, repeats, and the words known of this account: its address, its characters, the site's name). It is short on purpose, because the limit above is what stops a guesser; it is not a leaked-password list. A password that is already set is never checked against it, and keeps working.

A password is hashed, and compared, through `hashing` (`modules/account/password.go`) and nowhere else: each takes 64 MiB, and it is what bounds how many there are at once (`account.argon2.max_concurrent`).

What lets somebody into an account ends when its password or its address changes: `Store.endAccess`, in the same transaction, for `SetPassword`, `ResetPassword` and `ApplyEmailChange`. A new portal table whose rows do that (a session, a code, a token, a link) belongs in it. An account whose address nobody has confirmed belongs to whoever reads its mail: registering again with that address takes the first password away (`registeredAgain`), and the mail lets its reader choose one.

A game login has a second factor too, and it is the place, not a code (`modules/account/gameaddress.go` `addressGate`, `account.game_login.confirm_new_address`: `off`, `two_factor` — the default — or `all`). `VerifyGameLogin` asks it last, after the password, the account's status and its verified address: from a network the owner has approved (`portal_trusted_network`) the login goes on, from anywhere else it answers `VERIFY_RESULT_ADDRESS_UNCONFIRMED` → `LOGIN_RESULT_ADDRESS_UNCONFIRMED` → client byte 11, leaves a request (`portal_login_approval`) and tells the owner. The rule that must survive every change: **a place is approved only by something besides the password.** For an account with an authenticator app that is the second factor (a completed website login, turning two-factor login on, the dashboard's button — its session passed the second factor) and never the mailbox; for an account whose second factor is a mailed code it is either; for an account without two-factor login (`all` only) it is the mailbox (the mailed link, or verifying the address) and never anything a password-only session can do. `trustAfterSecondFactor` and `trustAfterMailbox` are the only two ways in, and each checks which kind of account it is looking at.

Two-factor login on the website comes in two kinds, and `Store.SecondStep` is the only place that says which an account has: an authenticator app (`stepApp`), or a code by mail (`stepMail`, `modules/account/mailstep.go`), which stops somebody who has the password and does nothing against somebody who reads the mailbox. Where a second factor is *required* (staff characters, `admin_required`) only the app counts: compare with `stepApp` there, and with `stepNone` where any will do.

What happened to an account is mailed to its owner (`modules/account/notices.go`): `tellOwner` after every change to how the account is got into, and `loginGuard.onNewPlace` after a login from a network it has not logged in from before. A right password with a wrong second factor is told too, and is `login.2fa_failed` in the audit log (`secondFactorFailed`).

Mail goes out through `Mailer.Send`, which takes 30 seconds at most, and never on the way of a request (`p.mailWG`). A sweep that mails many stops at the first failure and goes on the next time, so what says "told" is taken back for whoever was not (`UnclaimDeletionReminder`).

A character with a staff level is refused while its account has no two-factor login with an app (`account.two_factor.staff_required`, on by default; `Store.StaffWithoutTwoFactor`): `VERIFY_RESULT_STAFF_NEEDS_TWO_FACTOR`, client byte 11, asked after the password and before the address gate. It is about that character alone: the account's others log in, and stay logged in, as before.

The game website (`modules/website`, or another one) does not log anybody in: the portal owns the login and shares it (`modules/account/site.go`). `GET /api/v1/session` says whose session the browser has (contract `modules/account/openapi.yaml`, served at `GET /api/v1/openapi.yaml`; `openapi_test.go` holds every `/api/` route and every reply to it, as `modules/hiscore` does), `account.website.origins` names the origins that may read it from a browser and that `returnTo` on `/login` and `/logout` may point at, and `account.session.cookie_domain` puts the session cookie on a parent domain so the website's own server is sent it. All three are off by default. Every redirect that takes its target from the request goes through `returnTarget` — never `http.Redirect` on a request value directly — and a page only ever echoes a `returnTo` that passed it. The pages' `form-action` has to name those origins too (`contentSecurityPolicy`): Chromium holds the redirect after a form to it, and Go's test client does not, so a login that is stuck in every browser passes a test that only reads `Location`. This is the same-site half of "one login"; software on another site gets the other half, OpenID Connect.

Software that people have registered in the developer portal gets its tokens at the same `/oidc/token`, by the client credentials grant (`modules/account/apptoken.go`), whether or not `account.oidc` has clients. The rules about apps are not there and not in the APIs but in `pkg/apiaccess`, once: `Issue` gives out a token, `Gate` stands in front of an API. What must stay: a token says who asks and never what they may do — the gate looks access, limit and pause up again every ten seconds, so that pausing an app, deleting a secret and disabling the only account behind an app work at once; the test environment is open to every app and has no grants; a token is good in one environment; tokens and secrets are stored as hashes; `developer_grant.reviewed` = 0 puts an app under the API's shared limit. This is access to the operator's public data; what is a player's own is next.

**What is a player's own takes that player's consent** on top of an administrator's yes (`apiaccess.Personal` says which permissions those are; `developer.apis.playerdata.approval` can only be `review`). The rules are `pkg/apiaccess/consent.go`, the pages `modules/account/appconsent.go`: the app sends the player to `/oidc/authorize`, they pick **one character**, and the app gets a code (one minute, once, PKCE `S256`) for an access token (an hour) and a refresh token; `/oidc/revoke` and Settings end it. What must stay: a consent is about one character, and nothing an app is told or can try out says which characters are one person's (so an answer to it never differs by that); an app that is not registered, or an address that is not registered for it to the letter, is answered with a page and never a redirect; a consent is good only while its account is active and still has the character, neither deleted nor staff (`inForce`, asked again by the gate every ten seconds); a code that turns up twice takes back what it gave; a player's token opens no public API and an app's own opens no personal one (`ConsentMissing`); in the test environment people agree for `apiaccess.MadeUpPlayers`, never for a character of theirs. `/oidc/authorize` serves the login clients of `account.oidc` too: they are looked up first.

The portal is an OpenID Connect provider for other software (`modules/account/oidc*.go`, `account.oidc.clients`, off without clients): authorization code flow with PKCE, RS256 ID tokens, opaque access tokens for userinfo only, no refresh tokens, no self-registration; standard library only. What must stay: a request whose client or `redirect_uri` is not registered to the letter is answered with a page and never a redirect; the ID token and userinfo say the same (`oidcClaims`); `sub` is the portal account's id; `groups` speaks of the character whose name the person goes by and of no other; ending an account's sessions (`DeleteAccountSessions…`) also ends its codes and tokens. After a form, people are sent to another site by a page that goes on by itself (`leave`), not by a redirect: Chromium holds every redirect that follows a form to the page's `form-action`, those of the other site included.

## Architecture

### Service Lifecycle (dskit)

Everything in `pkg/dskit/` is a port of [Grafana's dskit](https://github.com/grafana/dskit). Services follow a strict state machine: `New → Starting → Running → Stopping → Terminated/Failed`. The key types:

- `services.Service` — the interface every long-running component implements
- `services.BasicService` — `New(startingFn, runFn, stoppingFn)` — the standard concrete impl
- `services.Manager` — starts/stops a group of services and notifies via `ManagerListener`
- `services.FailureWatcher` — wraps a Manager and surfaces any service failure as a channel event

### Module System

`pkg/dskit/modules.Manager` resolves a dependency graph of named modules and initialises them in topological order. Modules and their dependencies (from `cmd/goscape/app/modules.go`, where `X → Y` means X depends on Y so Y starts first):

```
common         invisible; no deps — exists only to anchor the graph
database       invisible; central-DB migration anchor (pkg/gamedb)      → common
telemetry      invisible; OpenTelemetry providers + optional Kafka
               event export                                            → common
packetcapture  invisible; optional wire-packet export to Kafka
               (pkg/tapper implementation)                             → common, telemetry
friends        friends server                                          → common, database
login          gRPC login service                                      → common, database, telemetry
world          TCP game server (world.Server)                          → common, login, friends, telemetry, packetcapture
ondemand       HTTP OnDemand server (dskit server + OnDemand)          → common, world
account        portal, AccountService and StaffService gRPC            → common, database, telemetry
hiscore        read-only hiscores JSON API (dskit server)              → common, database, telemetry
feed           the public event feed, list and stream (dskit server)   → common, database, telemetry
playerdata     a player's own data, for apps they agreed to (dskit)    → common, database, telemetry
website        the game's website, SSR (dskit server)                  → common, database
developer      the developer portal, SSR (dskit server)                → common, database
all            composite "run everything" target                       → ondemand, friends, login, world, account, hiscore, feed, playerdata, website, developer
```

`telemetry` and `packetcapture` are user-invisible: they are never a `--target`,
they arrive as dependencies of `login`, `account`, `world`, `hiscore`, `feed` and `playerdata`, and each runs only
when its own `enabled:` (not `enable:`) is true. Both default to off, and with them off
`world` receives the no-op `pkg/tapper.Tapper` and no Kafka client is created.

The world's own metrics live in `modules/world/metrics.go` (`goscape.world.*`):
Engine-TS's `Metrics.ts` set — players, NPCs, cycle and per-phase time, bytes
in and out, login time — recorded from the same `cycleStats` at the same point
of the cycle, plus a goscape-only breakdown of what scripts cost. They are
recorded only when the app root hands the world a meter (`Config.Meter`), which
it does exactly when `telemetry.enabled` is true; every call site checks
`s.metrics != nil`. Script names are a metric attribute only for the most
expensive scripts of each one-minute window (`scriptTopN`), the rest are summed
under `(other)` — do not add a per-script or per-player attribute without a
bound like that. `apiaccess.Metrics` counts the requests of our APIs the same way
(`goscape.api.requests`, by API, environment, kind of caller and result, never by
app: an app's own numbers are in `developer_usage`), and the sender of webhooks its
deliveries (`goscape.api.deliveries`).

Every event envelope in `pkg/eventspb` carries two **origin** fields beside
`world_id`/`account_id`: `revision`, the wire revision of the binary that
emitted it (`revision.Expected`), and `profile`, the emitting module's
configured deployment profile (`world.node_profile`, or the originating
world's profile off the request in `modules/login` and `modules/friends`).
One world id can be served by several revisions and profiles at once and
account ids are global across profiles, so neither pair alone identifies where
an event came from. `0` / `""` mean that it is about no world: a deleted character, a restriction
that staff gave from outside the game. Every
`eventspb.*Envelope` composite literal must set both — stamping cannot be
centralised, because `pkg/telemetry`/`modules/telemetry` are revision-neutral
and import neither `pkg/io/protocol/revision` nor any module —
and `cmd/goscape/app/origin_guard_test.go` fails, naming file:line, if a new
emit site forgets. `pkg/packetcapture` borrows its profile the same inert way
it borrows `world_id`. What `modules/login` and
`modules/friends` send has both halves of its origin, and the world id, from
the world's request, since one of each serves worlds of every revision.

Ask `telemetry.Enabled()` before making an event: a world makes thousands in a second, and most servers
have nobody to take them (`TestEvents_AreOnlyMadeForSomebody` fails otherwise). Where a player is
(`emitPosition`) is told when they have moved and once a minute besides. The session's id is made by the
world for each login, and is the same in the login, the logout, public chat, script errors and the
recording of the session.

`AuthEnvelope` alone also carries `portal_account_id` (tag 8): the portal account that owns the
character `account_id` names — the person, where the game `account` row is one of their characters.
`modules/login` sets it on its three auth events (from the account service's answer on a login, from
`portal_character` by name on a refusal and on a ban or mute) and tells the world, which sets it on the
logout event (`PlayerLoginResponse.portal_account_id`); `0` means none is known, which is always
the case for a login under the default `login.auth_mode: local`. The other envelopes carry `account_id`
only and are joined to the owner through the auth topic. By decision (2026-12-23) bans, mutes and
`staff_mod_level` stay on the character: do not make any of them follow the portal account. The
account-wide control is the portal account's `disabled` status.

A character in the game is a connection a world holds, not a row the account module can delete, so
`modules/account/gamesessions.go` (`gameSessions.end`) asks the friends service to relay a kick for every
character of an account that is logged in. Call it wherever an account's password stops being the way
in — today: disabling the account (gRPC and admin page), a password reset, a password change. It is
inert (and nil-safe) unless `account.friends_server_addresses` is set.

The services around the world know nothing of the game (`servicePackages` in
`cmd/goscape/app/services_guard_test.go` names their packages; the test fails on an import of anything
else). There is one version of them for the worlds of all revisions. What goes by the revision is asked
of `pkg/skill` (which skills there are, experience and levels) and `pkg/playersave` (what may be a save)
by a number: the one a world sends with its request in `modules/login` and `modules/friends`, and
`Config.Revision`, which the app sets, in `modules/hiscore`, `modules/feed`, `modules/playerdata`,
`modules/website` and the packet capture. Test what differs for every one of `skill.Revisions`.

What staff do from outside the game goes through `StaffService` (`proto/staff/staff.proto`, `modules/account/staff_service.go`), for a staff portal or other software of the operator's own, on the account service's gRPC port with a key of its own (`account.staff_token`, off by default). Its key can do less than `account.admin_token`, and that is the point of it. What must stay: a call that changes something has a `By by` (who, and why) and goes through `begin`; the character or account it is about comes from `character` or `account`, which refuse whatever is an administrator's or has a staff level; no reply holds a link, a password or another secret, and none changes a group. `TestStaffService_EveryMethod` holds each method to that by its shape, so a new one is covered as soon as it is in the proto. A character is `account.id` there, since staff software knows it from the event records; this is not one of our JSON APIs. The work itself is shared with the portal's admin pages (`setStatus`, `resetTwoFactor`, `renameByAdmin`, `scheduleDeletion`): change it there, not in one of the two.

A ban or mute is carried out in one place, `pkg/moderation` (`Apply`: the character's row, the event, the audit row, in this order), for the login service, which a world tells what happened in the game, and for `StaffService`. What a character that is in the game notices is not in it: the world has to be told besides (`gameSessions.restrict` in `modules/account/worlds.go`, which goes by the character's row each time, because it runs again some seconds later for a login that was on its way). A relay of the friends service says whether the event went out to the world (`RelayResponse.sent`); a world that is not connected has not heard of it, and whoever acts for a person tells them so. A reason that staff wrote is in the audit log only, never in an event, and goes when the account is deleted (`forgetReasons`).

Creating characters needs somebody to vouch for the account (`modules/account/gate.go`, `gate.providers`): its verified email address (`email`, one account a mailbox, no throwaway providers) or a linked Discord account (`discord`); either is enough, both are on by default, and Discord is never required while `email` is listed. `creationGate` is the only place that decides it.

The name an account goes by outside the game (`modules/account/displayname.go`, `portal_display_name`) is always one of its characters, picked by the owner: `account.displayName` in the session call, the header of the website, `preferred_username` for software that shares the login. Never let it be free text: that nobody else can carry a character's name is what the name is worth.

A character can be renamed (`modules/account/rename.go`: who may, and how often: an administrator always, its owner only where `account.rename.by_owner` is on, which by decision (2026-12-30) it is not by default; `pkg/charname`: what a name is and what depends on it). Its account row is the character: hang anything new on `account.id`, name it to others by `account.public_id`, and store no name anywhere else. What must stay: save files are called by `charname.SaveName` and are never moved or renamed; a character is renamed only while no world has it, and a login begins with `charname.Playing` in its transaction, which is what makes the two exclude each other; a name that was given up is held (`former_name`), because what a world still has to deliver goes by it, so a message from the game that names a character is looked up with `charname.Find`, and a login never is; whoever creates a character calls `charname.Created` in the same transaction.

Website sessions are rows (`portal_session`), listed and ended by their owner under Settings (`modules/account/handlers_sessions.go`). A form names a session by its row id, always together with the account (`DeleteSessionByID`); the token hash never reaches a page. Ending one is deliberately not a `gameSessions.end`: the password has not changed.

A portal table whose rows run out belongs in `DeleteExpired` (`modules/account/housekeeping.go`), which runs at start and hourly. Its condition must be the one the table's readers use, so that deleting a row never changes an answer. The audit log and the known networks have no such condition; their end is the operator's (`account.retention`).

Deleting an account (`modules/account/deletion.go`, `Store.DeleteAccount`) removes the `portal_account` row, so a new portal table must reference it `ON DELETE CASCADE`; `TestAccountDeletion_Flow` reads the whole database afterwards and fails on anything personal that is left, so give its account a row in the new table. What stays, by decision (2026-12-27): the characters' game `account` rows (names reserved, bans on record, `deleted_at` set), a hash of each linked identity, and the audit log's rows without details. Saves belong to `modules/login`, which goes by `deleted_at` (`deleted.go`); the account module never touches a save file. The same sweep announces each deleted character on the auth topic (`AuthEnvelope.account_deleted`), again daily for 30 days, so that whoever keeps the event records can erase theirs; a consumer has to bear the repetition.

What the world tells the login service and holds nowhere else — the save of a player who has left, a ban,
a mute, that a login came to nothing (`takeLoginBack`) — goes through `Server.untilAccepted` (`modules/world/login_delivery.go`), which tries until the
login service has it, on a goroutine that `saveWg` tracks, so that a stopping world waits for it
(`world.shutdown_save_timeout`). So a logout can arrive twice, and late: `PlayerLogout` in `modules/login`
changes nothing for a character who is in another world by then, and `saving` lets one save of a character
be handled at a time. Which world has a character is one statement over the character's row
(`account_login`), so that two login services on one database cannot both let it in, and
`session_uuid` there says which login it was: only that one can be taken back (`PlayerForceLogout`).
Saves are files that `modules/login/saves.go` alone reads and writes: through an `os.Root`, in the folder
of a profile whose name is checked, and written beside (`.new`) before they are moved to their place. An autosave is sent once; the next one, or the logout, makes up for it.

Who is in a world is the world's to say: each time that it has opened its stream of events at the friends
service, it sends the whole list (`announceWorld`, `modules/world/announce_world.go`). The list is made by
the tick and goes through `friendsMutationDispatcher`, as logins, logouts and chat modes do, so whatever
tells the friends service about a player has to go through it too.

A player's departure is the world's to report, although a login is the login service's:
`AuthEnvelope.logout` is emitted by `modules/world/logout_event.go` from `removePlayerOnTick`, once per
stay (a reconnect does not end one), with the time spent in the world and why it ended. The reason is
recorded where `loggingOut` is set, so set that flag through `Player.markLoggingOut(reason)` and never
directly (`TestLoggingOutIsOnlySetWithAReason`). It is not `client.closeReason`: that one is written when
somebody *asks* for a logout, which combat can refuse. Logins and logouts do not pair up one to one — a
crashed world sends no logouts, and a login the world turns away has none.

An item that reaches the ground because its owner died enters the world through
`WorldVars.AddObjOnDeath`, not `AddObj`: the game treats both alike, but the mark ends up in
the wealth event of whoever picks the item up (`ItemPickedUpEvent.dropped_on_death`). A new
opcode that drops what a player carries on their death must use it too. `StakeLostEvent` is
the third way wealth changes hands, beside trades and pickups.

A player's experience in a skill changes through `Player.recordXP`
(`modules/world/experience_event.go`) and nowhere else: it runs the change, compares before and
after, and sends `ExperienceEvent` and, when the level rose, `LevelUpEvent`. `AddXP`, `SetStat` and
`setLevelJS` are the reference's and send nothing by themselves, so wrap a new caller
(`TestExperienceIsOnlyChangedThroughRecordXP` fails otherwise) and set `by_command` when staff did it
rather than play. Amounts are tenths of a point, as the game stores them.

A login event says three things about the owner's portal account (`LoginEvent.account_age_days`, `disposable_email`, `discord_age_days`), worked out by the account service (`ownerFacts`). They are there so that the address and the Discord id never have to be in an event: add a fact, not the data it comes from.

Three event kinds are goscape's own operational records, not gameplay:
`WorldEnvelope.script_error` (every script the engine could not finish, from
`logScriptExecuteError`), `AuthEnvelope.login_failed` (every login the login
service refused, from the `PlayerLogin` wrapper — it carries the account id
when known and never the name the client typed) and `AuthEnvelope.restriction`
(a ban or mute issued in game, beside its audit row). A consumer that does not
know a payload kind sees an envelope with no payload, so a new kind can ship
before its consumers do.

Adding a new module: register it in `modules.go`, wire its dependencies, and add its config to `cmd/goscape/app/config.go`. It needs its place in the Helm chart too, which is `goscape/helm-charts`, one for all revisions: its config, and if it serves HTTP a route (`templates/httproutes.yaml`, `gateway.routes` in `values.yaml` and its schema), its `trusted_proxies` from `gateway.trustedProxies`, and a line in `make test-routes` there. The chart has routes and no gateway, and who may use an API is never the gateway's to decide. A key is taken out of the config, or renamed, only after the chart has stopped writing it: a server does not start with a key it does not know.

### Health checking

There is one process-wide readiness definition, `cmd/goscape/app.App.Ready`,
modelled on Grafana Loki (same dskit module/service system). It checks, first
failure wins: (1) no shutdown requested, (2) `services.Manager.IsHealthy()`,
(3) every wired module-specific `CheckReady` hook — today just
`world.Server.CheckReady`, the tick-loop staleness check (10s stale, 30s boot
grace) that used to be private to the ondemand `/healthz` route. It is the
analogue of Loki's `Ingester.CheckReady`.

That verdict reaches operators over three surfaces:

- `pkg/admin` — an optional HTTP listener (`admin.listen`, default `""`)
  serving `GET /healthz` (liveness, always 200) and `GET /readyz` (readiness,
  with a reason and every module's state). It is owned by `App.Run`, **outside**
  the module graph, because each goscape module owns its own listener: a
  `--target=login` host has no HTTP surface at all, and the probes must answer
  before, during and after module init. It is Loki's `internal_server`. Bind it
  inside the pod only — `/readyz` names modules and states. With
  `admin.pprof: true` (default off; refused without `admin.listen`) it also
  serves the Go profiler under `/debug/pprof/`, minus `cmdline`. `pkg/admin`
  therefore imports `net/http/pprof`, whose `init` fills
  `http.DefaultServeMux`: no goscape server may serve that mux
  (`TestNothingServesTheDefaultMux`).
- `grpc.health.v1` on every gRPC server (login, friends, account), via
  `pkg/dskit/grpcutil` (a port of dskit's `grpcutil.HealthCheck`). Whole-process
  status; the request's `service` field is ignored, as in dskit. Registration is
  unconditional and opens no port. `modules/account`'s admin-token interceptor
  exempts it — kubelet cannot send a token.
- The legacy ondemand `GET /healthz`, whose status codes and bodies are
  unchanged. It is the one surface that still treats `world.ErrStarting` (inside
  the boot grace) as 200; the app adapter in `initOnDemand` does that
  translation, so `modules/ondemand` never imports `modules/world`.

`--shutdown-delay` (default `0`) holds the process between SIGTERM and the
actual stop; during that window both readiness surfaces report not-ready while
the game keeps serving, so a pod drains from Service endpoints before it stops.

### Module Packages

Each feature module lives under `modules/<name>/` and contains:
- `config.go` — `Config` struct with `RegisterFlagsAndApplyDefaults` and `Validate`
- `<name>.go` — the top-level struct, `New(cfg, logger)`, and a `NewXxxService(...)` factory that wraps the server in a `services.BasicService`
- `server.go` — the network listener (TCP for world, HTTP via dskit server for ondemand)

### Networking

**OnDemand module** (`modules/ondemand/`): uses `pkg/dskit/server` which wraps `net/http`. Handlers are registered on `server.HTTP` (a `*http.ServeMux`).

**World module** (`modules/world/`): raw TCP server. `server.go` runs `net.Listen` → `Accept` loop → per-connection goroutine. Each connection goes through a `client` state machine starting at `ClientStateLogin`. ISAAC cipher streams are established after the login handshake.

**Hiscore module** (`modules/hiscore/`): like ondemand, an HTTP surface on `pkg/dskit/server` (the caller in `modules.go` owns the `*server.Server`, which supplies request logging, timeouts and source-IP extraction). Read-only over the `hiscore`/`hiscore_large` tables that `modules/login` writes on logout. Its contract is `modules/hiscore/openapi.yaml` (OpenAPI 3.0, embedded and served at `GET /v1/openapi.yaml`); `openapi_test.go` validates every route and every real response against it, so a route or a response field cannot change without the document. `guard` in `handlers.go` is what every route goes through: a Bearer token goes to `apiaccess.Gate`, a request without one is counted by its address (`backstop_rate`), and a bad token is an error rather than nobody. The test environment is the same `api` over `madeup.go`'s in-memory database, under `/test`: it has a path of its own because caches do not look at tokens, its players are described in `openapi.yaml` and must stay as they are, and a new route has to go through `prefix` to be in both. Operator guide: `main:docs/admin/hiscores-api.md` (docs site); design spec: `docs/superpowers/specs/2026-08-19-hiscore-api-design.md`.

**Event feed** (`pkg/feed`, `modules/feed`): what happens in the game, for other people's software; it is not the telemetry seam, and nothing in `pkg/eventspb` or on Kafka is ever in it. The way of an event: the world hands it to `feedReports` (`modules/world/feed_reports.go`, never waits, loses rather than blocks), which calls the login service's `ReportFeedEvents`, which calls `feed.Publish`; `modules/feed` reads. **Who and what may be in it is `pkg/feed`'s alone**, on both ways: `Publish` drops staff, banned and opted-out characters before an event gets a number, so that no gap tells of them, and `Read` leaves out whoever has become one since. Kinds are an allow list (`feed.Types`): a new kind needs a yes to "may anybody know this", no internal id, no place and nothing of staff or commands, a member of its own in `Event` and in `openapi.yaml`, and a made-up one in `modules/feed/madeup.go`. An event's number is its id and the cursor; numbers are given out under the lock on `feed_state`, so a reader never sees a lower one after a higher one. `PlayerDeleted` is told up to three days late on purpose (`feed.Deleted`), so that characters deleted together, those of one person, do not show up together. Events are kept for `feed.Keep`, and written only while a feed is served from the database (`feed.Serving`). One `hub` for each environment polls once a second for all streams; a stream holds no database connection while it is live, ends when `Gate.Still` says no, and must have something to write every `beatEvery`. The stream tests run in made-up time (`testing/synctest`, `httptest.NewTestServer`): keep them there.

**Webhooks** are the same feed sent instead of asked for. The team's side is `modules/developer/webhooks.go`, which only changes rows of `developer_webhook`; the sending is `modules/feed/webhooks.go`, in one process at a time (`feed.Take`); what the two agree on is `pkg/apiaccess/webhooks.go`; signing and the connection are `pkg/webhook`, after the Standard Webhooks specification. What must stay: every request to an address that somebody typed goes through `webhook.Client`, which looks at the address it connects to (`reachable`), follows no redirect and uses no proxy, and what it says went wrong tells nothing about our network or what was answered; nothing is delivered before the address has answered a challenge; a webhook gets events in order and none before the last delivery has arrived, and its place (`sent_to`) moves only with what arrived; events are read anew for each attempt, so that `pkg/feed`'s rules hold then too; a delivery's id stays the same when it is tried again. The secret is stored as it is, because signing takes it, and is shown once.

**Player data module** (`modules/playerdata/`): the API behind that consent, read-only. Whose data a request is about comes from its token (`apiaccess.App.Player`) and from nowhere else: never add a path or a parameter that names a player. Replies are `private, no-store`. Everybody's test environment is `madeup.go`, worked out from the clock and described in `openapi.yaml`, so it must stay as it is.

**Experience history** (`pkg/experience`): what players gained, by the hour and the skill, kept for `experience.Keep`. The way of a gain: `Player.recordXP` adds it to `experienceReports` (`modules/world/experience_reports.go`; adds up in memory, reports once a minute, never waits), which calls the login service's `ReportExperience`, which calls `experience.Record`; a report that comes twice is counted once (`experience_source`). It is written only while `modules/playerdata` says that it serves it (`experience.Serving`). It says when somebody played: nothing that shows it may do so without that player's consent.

**Ranks** (`modules/hiscore/ranks.go`): a rank is not counted from the top of the board for each request. Every 500th row is remembered for some minutes and a rank is counted from the last one above it, so the first 500 are exact and one further down can be some minutes old. A query over a board is made for the index that it has: `h.value <= ?` beside the exact condition, and no `ORDER BY` that would have SQLite take another one; measure a new one with some 100,000 players.

**Website module** (`modules/website/`): server-rendered pages on `pkg/dskit/server`. It has no accounts, no forms of its own that change anything, and only reads the database; keep it that way. Who is logged in comes from the portal's session call (`pkg/portallogin`; the session cookie alone is passed on, and a portal that does not answer means a page for nobody, never an error). Ranks come from `modules/hiscore`'s store, so that the visibility rules exist once. News are Markdown files in `website.news_dir`, rendered by goldmark with raw HTML left out. `shared_login_test.go` runs the real portal and the real website side by side; it is what holds the two halves of the shared login together, since neither module imports the other outside that test.

**Developer module** (`modules/developer/`): the developer portal, server-rendered, on `pkg/dskit/server`. Teams own everything; everybody has a personal one, and any other is entered by accepting an invitation. The portal logs nobody in, asks for no password and issues no token: that is `modules/account`'s. It needs a session whose account has a verified address and an authenticator app (`missing`; a code by mail does not do). What must stay: every page and form about something of a team's goes through `member()` and then through a store method that takes the account and finds the thing through `developer_member` (`change` for whatever writes: it takes the team's row first, so that a limit and "a team has a lead" hold when two people act at once); a thing of a team one is not in is a 404, never a 403; an app's secret and an invitation's link are shown on the one page that answers their creation and stored as a hash; the text a page says after an action comes from `notices` by its key, never from the address. What it says about an API comes from that API's own OpenAPI document (`catalogue.go`), with this deployment's addresses put in; an API without an address in `developer.apis` is not offered. Who may use what is decided here and nowhere else (`store_access.go`): access at once or after a review (`approval`), a higher limit always after a review, one open request for each app and permission. The administrators' pages (`/admin`) are for the account portal's `admin` group and 404 for everybody else; whatever they do is in `portal_audit_log`, and nobody is mailed about it, except that an API ends. `TestAccess` tries every route as everybody who must not get at it and fails on a route it does not know. The login of the two sites beside the portal is one package, `pkg/portallogin`.

**Login / friends / account modules**: gRPC listeners. `account` runs two — the server-rendered portal over HTTP and `AccountService` over gRPC.

**Who is online** (`modules/friends`) is what the worlds say: `WorldConnect` carries the whole list of a world and replaces what was known of it, logins and logouts change it in between, and a world without a stream for a minute (`worldAway`) has nobody online. Nothing on the two kinds of streams is dropped in silence: a player's holds the last state of each friend, and one who leaves too much unread is cut off to begin anew.

**What goes to Kafka** (events, the packet capture) is pushed into a `pkg/shipper` buffer, which never waits and drops the oldest, and is taken from there by a `shipper.Shipper`. Never give the client a record with a context that ends with the stop: it drops it then. Topics with a character's events are keyed by `account_id`.

### Our JSON APIs

`modules/hiscore`, `modules/feed`, `modules/playerdata` and the `/api/` half of `modules/account` are written one way, and a new API follows it:

- Its contract is an OpenAPI document beside the code, held to the code by an `openapi_test.go` (`pkg/openapitest`). The document leaves objects open (no `additionalProperties: false`): a new field must not be a breaking change. The test is the one that is strict.
- `tools/apicheck/ruleset.yaml` holds the rules every document meets (`make api-lint`). Our own are in `functions/apiStandard.js`, and `testdata/broken.yaml` breaks each: a new rule needs a line there, or the check fails.
- `make api-breaking` fails on a change that breaks software written for an API. Add instead of changing. One that is meant needs a commit whose message has a paragraph beginning `BREAKING CHANGE:`. An enum that can grow is `x-extensible-enum`.
- What cannot be added is a new version beside the old one, and the old one is retired by the steps below; the formats of events and webhooks are part of their API's version.
- Names are in camelCase, enum values and error codes in CamelCase. (OAuth and OpenID Connect names are those of their standards.)
- A limit for each address goes by `clientip.LimitKey` with the module's `trusted_proxies`: the address, or the /64 network of an IPv6 one, since whoever has one has all of it. `clientip.From` is for the address itself. Neither believes a header otherwise: callers write headers too. The `log_source_ips_*` settings of the dskit server believe any, and are for the request log alone.
- An error is written with `pkg/problem`: RFC 9457, a stable `code`, `retryable`. Name the code for what is wrong (`PlayerNotFound`), and say in `detail` what to do.
- A character is named by its **public id and its name together** (`{id, name}`). The id is `account.public_id`: random, for good, kept when the character is deleted. The database gives it (trigger on SQLite, default on PostgreSQL), so code that creates characters leaves it alone. `account.id` never leaves goscape, and that includes what looks opaque, like a paging cursor.

**How a version of an API ends** (`pkg/apiaccess/ending.go`; migration `000022`): an administrator deprecates it in the developer portal (`modules/developer/ending.go`), with the day it ends on (`EndingNotice`, 30 days, at least) and what to use instead; from that day on it answers `410 VersionRetired`; after `QuietFor` (7 days) of that it can be retired. The steps are the API's (`apiaccess.Version`), and each API goes by them because its `guard` begins with `Gate.Announce`, which also puts `Deprecation`, `Sunset` and `Link` on every reply. What must stay: deprecating and retiring cannot be undone, and the day can be put off but never brought forward, since software was planned by it; until the day nothing changes for an app that has access, and no app gets it anew; once it is over nobody is answered, whatever their token, the document included, streams end and webhooks get nothing, but it is still counted which apps ask, because that is how an administrator sees who has not noticed; only retiring deletes anything; while the database does not answer, a version stays what it was. The leads of teams whose apps have access, and have not moved on to another version, are mailed by the housekeeping of `modules/account` (`endings.go`), once for each step (`Warnings`, claimed before sending). A new API needs a `Version` in `versions`, its own `ending_test.go`, and `410` on every operation of its document.

**Two versions of an API** share one permission (`Version.Permission`), and by decision (2026-12-29) whoever has access to one has it to the next, unasked: grants, requests, consents and the scopes of tokens know nothing of versions. No API has a second one yet; `apiaccess.Pretend` gives the tests one (`versions_test.go`, in `pkg/apiaccess` and `modules/developer`). What must stay: access from after a version was deprecated opens the others and not that one (`late` in SQL, `Ending.Opens`); while one version is not deprecated nobody is refused access and no request is declined (`Lasting`); retiring a version deletes only what no other one needs, so access and consents go with the last of them; requests are counted for each version (`developer_usage.version`), and an app that uses another one and asks nothing of this one has moved on (`movedOn`): it is not mailed and not reminded; a webhook is of one version of the feed (`developer_webhook.version`). Of what is a player's own, a version that shows more than the one before takes a permission of its own, so that an administrator and each player are asked: to share the permission is to say that it shows nothing more. To add a version: a `Version`, its own `Gate`, `guard`, document and `ending_test.go`, and an entry in `catalogue`; the module's `sayServing` has to ask the gates of all its versions; and for the feed, the sender has to know which version a webhook is of, and `sends`, `createHook` and `mayHook` name `FeedV1`.

### Binary I/O

`pkg/io/packet/` contains the core RS2 binary packet buffer:
- `Packet` — wraps `bytes.Buffer` with RS2-specific read/write methods (`G1`/`P1`, `G4`/`P4`, `GJStrLF`/`PJStrLF`, `RSADec`/`RSAEnc`, etc.)
- Bit-level I/O on the same `Packet` — `AccessBits()`/`AccessBytes()` switch modes; `GBit`/`PBit` read/write n bits

`pkg/io/protocol/` defines `Operation` (opcode + payload size constant) and `CheckPacketLength` for handling partial TCP reads. Dynamic packet sizes use `-1` (1-byte length prefix) or `-2` (2-byte length prefix).

`pkg/io/protocol/login/req/` and `resp/` implement `encoding.BinaryMarshaler` / `encoding.BinaryUnmarshaler` for the RS2 login protocol packets.

`pkg/io/isaac/` — ISAAC PRNG used for packet encryption after login.

### Signal Handling

`pkg/dskit/signals.Handler` intercepts OS signals. When embedded inside a module, `DisableSignalHandling` replaces it with a no-op channel — the `App` root owns the single real signal handler and calls `sm.StopAsync()` on the `services.Manager`.
