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
make check-notices vulncheck             # licences to pass on; known vulnerabilities the code can reach

make reference            # pack with Engine-TS (engine.lock) and run the tests that compare with it
make fuzz FUZZTIME=5m     # each fuzz target for a while
```

Workflows under `.github/workflows/` name every third-party action by full
commit hash with the version in a comment (`owner/repo@<hash> # vX.Y.Z`);
`cmd/goscape/app/workflows_guard_test.go` fails on a tag or branch reference.

The programs that the checks run (linters, syft) are in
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
fatal boot error, and so is a second YAML document. A key without a value
(`world:`) keeps its default (`Config.ReadYAML`).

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

## Architecture

### The services around the world

`login`, `friends`, `account`, `hiscore`, `feed`, `playerdata`, `website`, `developer`, `telemetry` and `packetcapture`, the database, the gRPC services, the events and dskit are not in this repository. They are the Go module `github.com/goscape/goscape-services`, one for all revisions, and `go.mod` says which version of it this branch has. Its CLAUDE.md has the rules they keep to: read it before changing what talks to them. Folders such as `modules/login` and `pkg/gamedb` named here are folders there.

What this repository does for them is in `cmd/goscape/app/modules.go`: it starts them, and hands in what they cannot know (`revision.Expected`, `internal_grpc.token`, the world's id and profile). To change both sides at once, put the two clones into a `go.work` outside of them.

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

### Binary I/O

`pkg/io/packet/` contains the core RS2 binary packet buffer:
- `Packet` — wraps `bytes.Buffer` with RS2-specific read/write methods (`G1`/`P1`, `G4`/`P4`, `GJStrLF`/`PJStrLF`, `RSADec`/`RSAEnc`, etc.)
- Bit-level I/O on the same `Packet` — `AccessBits()`/`AccessBytes()` switch modes; `GBit`/`PBit` read/write n bits

`pkg/io/protocol/` defines `Operation` (opcode + payload size constant) and `CheckPacketLength` for handling partial TCP reads. Dynamic packet sizes use `-1` (1-byte length prefix) or `-2` (2-byte length prefix).

`pkg/io/protocol/login/req/` and `resp/` implement `encoding.BinaryMarshaler` / `encoding.BinaryUnmarshaler` for the RS2 login protocol packets.

`pkg/io/isaac/` — ISAAC PRNG used for packet encryption after login.

### Signal Handling

`pkg/dskit/signals.Handler` intercepts OS signals. When embedded inside a module, `DisableSignalHandling` replaces it with a no-op channel — the `App` root owns the single real signal handler and calls `sm.StopAsync()` on the `services.Manager`.
