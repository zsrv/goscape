# Operations runbook

This page covers the recurring operational tasks for a running goscape server: backing up its state, managing the login RSA key, watching its health, restarting and upgrading it, and packing the game cache. It assumes you already have a server running — see the [Quick start](<https://goscape.github.io/goscape/rev-245.2/admin/quickstart/index.md>) to get there, and the [Administrator's overview](<https://goscape.github.io/goscape/rev-245.2/admin/index.md>) for the modules, ports, and data layout the tasks below refer to.

## Backups

A goscape server keeps its durable state in **two independent places**. A complete backup must capture both; either one alone is not a full restore.

| State | What it holds | Where it lives | Written by |
| --- | --- | --- | --- |
| Central database | Accounts, bcrypt password hashes, staff levels, membership, ban/mute timers, sessions, hiscores, friend and ignore lists, private/public chat logs, login history | SQLite file `data/goscape.db` (default), or a PostgreSQL database | `login` and `friends` |
| Player save files | One binary `.sav` per account per profile — position, appearance, stats and XP, inventory, playtime, and the rest of a character's progress | `data/players/<profile>/<username>.sav` (default). A renamed character's file keeps [the name it was created with](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#renaming-a-character>) | `login` only |

The database path is set by `database.sqlite.dsn` (default `data/goscape.db`) or, for the PostgreSQL backend, `database.postgres.dsn`. The save directory is set by `login.save_path` (default `data/players`). See [Configuration](<https://goscape.github.io/goscape/rev-245.2/admin/configuration/index.md#choosing-a-database-backend>) and the [Config reference](<https://goscape.github.io/goscape/rev-245.2/admin/config-reference/index.md>) for these keys.

> [!WARNING]
>
> **Player saves and the database are separate — back up both**
>
> The `login` module writes player `.sav` files to the local filesystem, while the account and social data live in the central database. In a single-host deployment both sit under the same `data/` directory. In a [multi-host deployment](<https://goscape.github.io/goscape/rev-245.2/admin/deployment/index.md#3-multi-host-central-management-plus-world-hosts>) with the PostgreSQL backend they are on different machines: the database is on the PostgreSQL host, and the saves are on whichever host runs the `login` module. Back up both locations.

### Backing up the SQLite database

The SQLite backend runs in **WAL mode** (write-ahead logging), so the on-disk state is spread across `data/goscape.db` plus its `-wal` and `-shm` sidecar files. A naive copy of only the `.db` file while the server is running can miss committed data still in the WAL.

1. **Cold copy (simplest, guaranteed consistent).** Stop the server (see [Restarts & upgrades](<#restarts-upgrades>)), then copy the `.db` file and the whole `data/players/` tree. With the process stopped there is nothing to race.
2. **Online copy.** If you cannot stop the server, use SQLite's own backup mechanism (for example `sqlite3 data/goscape.db ".backup 'backup.db'"` or `VACUUM INTO`), which produces a consistent snapshot across the WAL. Copy `data/players/` alongside it.
3. **Filesystem or volume snapshot.** An atomic snapshot of the volume holding both `data/goscape.db` (with its WAL files) and `data/players/` captures a consistent point-in-time image of everything at once.

### Backing up the PostgreSQL database

With the PostgreSQL backend, back up the database with the tools you already use for PostgreSQL — a logical dump (`pg_dump`) or your cluster's physical/base-backup mechanism. Remember that the `.sav` player files are **not** in PostgreSQL: back up the `login.save_path` directory on the login host separately.

### Restoring

To restore, put the server in a stopped state, replace the database (restore the SQLite file, or `pg_restore`/`psql` the dump) and the `data/players/` tree from the same backup point, then start the server. The `database` module brings the schema up to date at startup, so restoring a database from an older server revision migrates forward automatically on the next boot.

## Login RSA keys

The world server decrypts the RSA-protected login block using an RSA private key. Out of the box it uses a **built-in default key compiled into the binary**, and the matching public key is baked into the stock Java client, so login works with no setup.

> [!CAUTION]
>
> **The built-in key is a known, public development key**
>
> The default key is a **512-bit** key whose private half is published in the goscape source (`pkg/io/protocol/rsakey.go`). Anyone can read it and decrypt the login handshake, so it offers **no protection** for real credentials. Treat it as a development convenience only. For any internet-facing or production deployment, generate your own key, wire it into the server, and rebuild the client with the matching public key.

### Generating a key

Use the `goscape-cli` tool to generate a keypair:

```bash
goscape-cli rsa gen --bits 1024 --out-dir ./keys
```

This writes two files into `--out-dir` (default the current directory):

- `private.pem` — the RSA private key (PKCS\#1), for the server.
- `public.pem` — the RSA public key (PKIX).

It also prints the modulus (**N**), public exponent (**E**), and private exponent (**D**) in the forms you need to bake the matching public key into the Java client (its `LOGIN_RSAN` / `LOGIN_RSAE` constants). `--bits` defaults to `1024`.

> [!WARNING]
>
> **Keep the modulus within the login wire limit**
>
> The RSA login block is length-prefixed with a **single byte**, so a modulus larger than about 254 bytes (roughly a 2032-bit key) overflows the wire format and breaks login. `goscape-cli rsa gen` prints a warning when you exceed this limit. A 1024-bit key is the tested default and stays well within it.

### Inspecting a key

`goscape-cli rsa info` prints the N / E / D bake values for a key. Pass a PEM path to inspect that key, or pass no path to print the **built-in default key**:

```bash
goscape-cli rsa info ./keys/private.pem   # a specific key
goscape-cli rsa info                       # the built-in default key
```

### Wiring the key into the server

Point the world module at the private key with `world.rsa_private_key_path`:

```yaml
world:
  rsa_private_key_path: /etc/goscape/login-rsa/private.pem
```

The file may be PKCS\#1 or PKCS\#8. When the key path is empty, the server falls back to the built-in default key. Whichever key the server uses, **the client must carry the matching public key** — otherwise the server cannot decrypt the login block and logins fail.

On Kubernetes the private key is supplied as a mounted Secret rather than a file on disk; the Helm chart mounts it read-only and sets `world.rsa_private_key_path` for you. See [Deployment scenarios](<https://goscape.github.io/goscape/rev-245.2/admin/deployment/index.md#4-kubernetes-with-the-helm-chart>).

## Health & monitoring

### The `/healthz` endpoint

The OnDemand HTTP server (default port **8080**) exposes `GET /healthz`. It is a **readiness** signal that reflects the game tick loop, not just whether the port is open:

| Situation | Response |
| --- | --- |
| OnDemand running without a world (standalone) | `200` — the process is up |
| World wired, before the first game tick, within a 30-second boot-grace window | `200` — "starting" |
| World wired, boot grace elapsed with still no first tick | `503` — "no first tick" (startup wedged) |
| World wired, last tick within the last 10 seconds | `200` — healthy |
| World wired, last tick older than 10 seconds | `503` — "tick stale" (tick loop stalled) |

Because it tracks the tick loop, `/healthz` catches a world that still accepts TCP connections but has stopped processing — a failure a plain port check cannot see.

> [!NOTE]
>
> **This is a readiness signal, not liveness**
>
> A `503` means "do not send this instance traffic right now"; it does not mean "restart me": the instance should be taken out of rotation and it heals itself on the next healthy tick. The Helm chart no longer probes this route by default — it probes the admin listener described below, which applies the same tick check to every deployment mode, Management included. With `admin.enabled: false` the chart falls back to this route as the readiness probe of the modes that run OnDemand.

### The `/debug/status` endpoint

`GET /debug/status` on the same HTTP server returns a small JSON snapshot for eyeballing tick health and load:

```json
{
  "world_wired": true,
  "ticking": true,
  "last_tick_age_ms": 42,
  "current_tick": 10381,
  "players_online": 17,
  "tick_ms": 12
}
```

`tick_ms` is the duration of the last tick cycle (the target cadence is \~600 ms), and `last_tick_age_ms` is how long ago the last tick landed — a rising value is the same signal `/healthz` turns into a `503`.

### The admin listener: `/healthz` and `/readyz` for every target

The OnDemand routes above exist only where OnDemand runs. A host running just `target: login` or `target: friends` serves no HTTP at all. The **admin listener** gives every target the same two probe routes on a port of its own:

```yaml
admin:
  listen: "127.0.0.1:9100"   # empty (the default) = off
```

| Route | Meaning |
| --- | --- |
| `GET /healthz` | **Liveness.** `200` as soon as the process is up. It checks nothing else, on purpose: a process that is only not ready should be taken out of rotation, not restarted. |
| `GET /readyz` | **Readiness.** `200` when no shutdown is in progress, every module is running and — where a world runs — its tick loop ticked recently; otherwise `503` with a reason and each module's state. |

Bind it where only you and your supervisor can reach it: `/readyz` names the modules a process runs and the state of each. The Helm chart turns it on by default (`admin.enabled`, port 8083) and points every workload's liveness and readiness probes at it; the port is in no Service.

The login, friends and account gRPC ports also answer the standard `grpc.health.v1` health check, with the same whole-process verdict.

### Metrics

With the telemetry module on, the server exports OpenTelemetry metrics to the collector you name:

```yaml
telemetry:
  enabled: true
  otlp:
    endpoint: "otel-collector:4317"
```

A world then reports on itself. All durations are in milliseconds:

| Metric | What it tells you |
| --- | --- |
| `goscape.world.players`, `goscape.world.npcs` | How many players and NPCs are in the world. |
| `goscape.world.cycle.duration` | How long each game cycle (tick) took. The budget is 600 ms; a world that regularly comes near it is overloaded. |
| `goscape.world.cycle.phase.duration` | The same, split by `goscape.world.cycle.phase`: `world`, `client_in`, `npc`, `player`, `logout`, `login`, `zone`, `client_out`, `cleanup`. This is where to look when the cycle is slow. |
| `goscape.world.network.io` | Bytes received from and sent to game clients, by `network.io.direction`. |
| `goscape.world.login.duration` | How long the login server took to answer each login. Its count is the number of login attempts. |
| `goscape.world.script.duration`, `.instructions`, `.runs` | What the content scripts cost, by `goscape.script.name`, for the 20 most expensive scripts of each minute; everything else is added up under `(other)`. A script that suddenly leads this list is the usual reason for a slow `player` or `npc` phase. |

The first five are the metrics the upstream engine keeps, under OpenTelemetry names; the script costs are a goscape addition.

The hiscores API, the event feed and the [player data API](<https://goscape.github.io/goscape/rev-245.2/admin/player-data/index.md>) count what they are asked for:

| Metric | What it tells you |
| --- | --- |
| `goscape.api.requests` | Requests, by `goscape.api.name`, `goscape.api.environment` (`production`, `test`), `goscape.api.caller` (`app` with a token, `anonymous` without) and `goscape.api.result` (`admitted`, `refused`). What a single app asks for is in the [developer portal](<https://goscape.github.io/goscape/rev-245.2/admin/developer-portal/index.md#administration>). |
| `goscape.api.streams` | Live streams of the [event feed](<https://goscape.github.io/goscape/rev-245.2/admin/event-feed/index.md>) that are open, by `goscape.api.name` and `goscape.api.environment`. |
| `goscape.api.deliveries` | Requests to [webhooks](<https://goscape.github.io/goscape/rev-245.2/admin/event-feed/index.md#webhooks>), by `goscape.api.name`, `goscape.api.environment` and `goscape.api.result` (`delivered`, `failed`). A delivery that is tried again counts each time. |

With telemetry off, the default, nothing is measured.

### Profiling

The metrics tell you *that* a cycle is slow or that memory grows. To see *where*, turn on the Go profiler on the admin listener:

```yaml
admin:
  listen: "127.0.0.1:9100"
  pprof: true                # default false; needs `listen`
```

```bash
go tool pprof 'http://127.0.0.1:9100/debug/pprof/profile?seconds=30'   # CPU, 30 s
go tool pprof http://127.0.0.1:9100/debug/pprof/heap                   # memory
curl 'http://127.0.0.1:9100/debug/pprof/goroutine?debug=2'             # what every goroutine is doing
```

In Kubernetes, set the chart's `admin.pprof: true` and reach the port with `kubectl port-forward`.

> [!WARNING]
>
> **Leave it off when you are not using it**
>
> A heap profile shows what the process holds in memory and a CPU profile costs the process time for as long as the caller asks. Turn the profiler on only while the admin listener cannot be reached from outside the host or pod. The server refuses to start with `pprof: true` and no `listen`.

### Logs

Logging is configured at the top level and, optionally, per module:

- `log_level` — minimum severity: `trace`, `debug`, `info`, `warn`, or `error` (default `info`).
- `log_format` — `text` (default) or `json`. Use `json` when shipping logs to an aggregator.
- A per-module `log_level` inside a module's section overrides the global level for that module only (YAML-only; there is no CLI flag). The `ondemand` module does not support `trace`; the `world`, `login`, and `friends` modules do.

See [Configuration](<https://goscape.github.io/goscape/rev-245.2/admin/configuration/index.md#logging-and-per-module-log-levels>) for the full logging model.

## Restarts & upgrades

### Stopping the server cleanly

Send the process `SIGINT` (Ctrl-C) or `SIGTERM`. A single signal handler at the top of the process asks every module to stop in reverse dependency order — each module waits for its dependents to stop first — no module installs its own handler. As the world module stops, its tick loop runs a **final save-all**: every still-online player is saved and logged out, and the world waits until the login service has accepted the saves. A clean signal-based stop therefore preserves player progress made since the last autosave.

If the login service is away at that moment, for example because both are being upgraded, the world goes on trying for up to `world.shutdown_save_timeout`, one minute by default. What has not been accepted by then is lost, and those players go back to their last autosave, up to 15 minutes. **Whatever stops the process has to wait longer** than this and `shutdown_delay` together: `docker stop` waits for 10 seconds unless it is told otherwise (`-t 90`), and Kubernetes for 30 (the Helm chart sets 90).

While a world runs there is no such limit: the save of a player who has left, a ban and a mute are kept and tried again until the login service has them.

> [!NOTE]
>
> **One failure also stops everything**
>
> The process has no partial, half-running state. If any single module fails, the App stops the whole group and the process comes down. See the [service lifecycle](<https://goscape.github.io/goscape/rev-245.2/admin/index.md#service-lifecycle>) in the overview.

### In-game reboot commands

The engine also supports operator-scheduled reboots issued from the in-game admin console: `::reboot` and `::slowreboot <seconds>`. Both are gated on staff level 3 or higher **and** production mode.

> [!WARNING]
>
> **Reboot commands are inert unless production mode is on**
>
> `::reboot` and `::slowreboot` only take effect when `world.node_production` is `true`. Under the default `world.node_production: false` they do nothing — the operator path for stopping the server is the OS signal above. (The Helm chart sets it to `true`.) A world other people can reach should have it on for [a more important reason](<https://goscape.github.io/goscape/rev-245.2/admin/deployment/index.md#before-you-let-other-people-in>).

When production mode is enabled:

- **`::reboot`** schedules the shutdown on the current tick (effectively immediate).
- **`::slowreboot <seconds>`** schedules the shutdown after `ceil(seconds × 1000 / 600)` ticks and broadcasts a countdown timer to every connected player. Calling it with no argument does nothing.

Once a reboot is scheduled, the shutdown proceeds in stages: during the final \~50 ticks (\~30 seconds) new logins are rejected so nobody is admitted only to be evicted; at the shutdown tick every player is logged out (with a save); any player still stuck after \~1024 ticks (\~10 minutes) is force-removed; and once the world is empty, the world's run loop returns `modules.ErrStopProcess`, which tells the module manager to stop **every** module and bring the whole process down cleanly (exit status `0`, which `app.go` logs at info as a requested stop).

> [!NOTE]
>
> **A completed reboot exits the whole process — run under a supervisor**
>
> A finished `::reboot` / `::slowreboot` stops the entire process, not just the world module: once the countdown has drained the players, the world signals a process stop and the module manager brings OnDemand, login, and friends down alongside it, exiting cleanly with status `0`. This matches upstream Engine-TS, whose `World.ts` `processShutdown` calls `process.exit(0)`. Because the process exits rather than lingering, run goscape under a process supervisor — a systemd unit with a restart policy, or a Docker / Kubernetes restart policy — so it relaunches (on the new binary, for an upgrade) after a reboot completes; this is the same operational model as upstream. A completed reboot no longer leaves the process half-alive, so the stale-tick `/healthz` `503` above does not arise from it. To stop the process **without** the reboot semantic — a routine restart that is not operator-scheduled from in-game — send `SIGTERM`; that path is also clean and saves every online player.

### Upgrading the binary

An upgrade is, in the normal case, **replace the binary and restart** against the same config and cache. Watch for these couplings:

1. **Verify the config first.** Config decoding is strict — an unknown key is a fatal boot error — so a config carried forward from an older revision that still names a since-removed key will fail to start. Validate it before you cut over:

```bash
goscape --config.file /etc/goscape/goscape.yaml --config.verify=true
```

Nothing binds a port; the command exits `0` if the config is valid. See [Verify a config before booting](<https://goscape.github.io/goscape/rev-245.2/admin/quickstart/index.md#verify-a-config-before-booting>).

1. **Back up the database before migrating.** The `database` module runs schema migrations automatically at startup, before `login` and `friends` come up. The migrations are forward-only, so if you ever need to roll back to the previous binary you roll back by restoring the pre-upgrade database backup — take one first (see [Backups](<#backups>)).
2. **Repack the cache when the engine expects a newer one.** The cache format is tied to the engine revision. When you upgrade across revisions, repack the cache from source with the new revision's tooling — see below.

#### Upgrading to the version with the game's website

These things behave differently from the version before it, on every revision:

- **Staff characters need two-factor login** on their portal account (`account.two_factor.staff_required`). Only with `login.auth_mode: account`; see [Staff characters need two-factor login](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#staff-characters-need-two-factor-login>).
- **Audit log rows older than a year are deleted**, and networks an account has not logged in from for 180 days. Set `account.retention` before the upgrade to keep them; see [What is kept, and for how long](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#what-is-kept-and-for-how-long>).
- **Owners can delete their portal account**, with 30 days to change their mind. `account.deletion.wait: 0` leaves it out; see [Deleting an account](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#deleting-an-account>).
- **A verified email address is enough to create characters** (`account.gate.providers: [email, discord]`). Until now it took a linked Discord account or an admin's approval. Set `providers: [discord]` to keep it that way; see [Who may create characters](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#who-may-create-characters>).
- **Owners are mailed about logins from new places** and about changes to how their account is got into; see [Mail about the account](<https://goscape.github.io/goscape/rev-245.2/admin/accounts/index.md#mail-about-the-account>).
- **There is a new kind of auth event**, `account_deleted`, and login events have three more fields. Only with event export on. Software that reads the events has to pass over a kind it does not know.

#### Upgrading to the engine of December 2026

In December 2026 rev-225, rev-244, rev-245.2 and rev-254 moved to the engine upstream uses on rev-274, and rev-274 to its newest state. A server from before that needs these steps:

- **Pack the cache again**, from the current content. rev-225, rev-244 and rev-245.2 refuse the scripts of an older cache, and rev-225 takes its list of songs from the pack.
- **Remove the settings that are gone** (not needed on rev-274). An unknown key stops the start:

  | Setting | Gone from |
  | --- | --- |
  | `login.graceful_shutdown_timeout`, `world.graceful_shutdown_timeout` | rev-225 to rev-254 |
  | `world.node_max_npcs`, `world.node_max_players` | rev-225 to rev-254 |
  | `ondemand.websocket.ws_ondemand` | rev-244 to rev-254 |
  | `world.node_submit_input`, `world.node_walktrigger_setting`, `world.node_limit_bytes_per_tracking_session` | rev-225 to rev-245.2 |
- **On rev-225, rename** `friends.node_profile` to `friends.profile`, `world.node_rate_limit_address_login` to `world.node_ratelimit_address_login` and `world.node_rate_limit_device_login` to `world.node_ratelimit_device_login`.
- **On rev-244, rev-245.2 and rev-254, update goscape-client together with the server.** The client gets its game files over the file connection now; the `/ondemand.zip` an older one asks for is gone.
- **On every revision, set `ondemand.websocket.trusted_proxies` if browser players come through a web proxy.** List the proxy's addresses or networks. Until now the server believed the address any visitor wrote into `CF-Connecting-IP` or `X-Forwarded-For`; now it reads `X-Forwarded-For`, and only from the proxies listed. Without the setting those players all have the proxy's address, for address bans and login limits too.
- **On every revision, set `trusted_proxies` of `hiscore`, `feed` and `playerdata` for the ones that are behind a proxy**, for the same reason: see [Behind a reverse proxy](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md#behind-a-reverse-proxy>).

On rev-225 to rev-254 the server asks each client every few minutes for a short recording of its mouse and keyboard, and logs out one that sends nothing (not with `world.node_debug`). The original clients and goscape-client answer; a home-made client has to as well. Unless the player was reported, the recording is thrown away.

## Cache packing

The **game cache** is the packed data the server hands to clients and reads maps from. Two modules consume it: OnDemand serves cache archives to connecting clients over HTTP, and the world server reads map data from `world.cache_path` (default `./data/pack`).

### Packing the cache

`make content` fetches the game's files for the revision, and `make pack` packs them, by the `goscape-cli pack` subcommand:

```bash
make content    # once
make pack
```

The Makefile passes three directories, each overridable as a make variable:

| Make variable | `goscape-cli pack` flag | Default | Contents |
| --- | --- | --- | --- |
| `CACHE_SRC_DIR` | `--src-dir` | `data/src` | Source content to pack |
| `CACHE_OUT_DIR` | `--out-dir` | `data/pack` | Packed output — point `world.cache_path` and OnDemand at this |
| `CACHE_RAW_DIR` | `--raw-dir` | `data/raw` | Engine-owned raw blobs (the `wordenc` Jagfile) |

For example, to pack from a different source tree into a different output directory:

```bash
make pack CACHE_SRC_DIR=/path/to/content CACHE_OUT_DIR=/srv/goscape/pack
```

### When to repack

Repack the cache whenever:

- **The source content changes** — maps, object/NPC/item configs, scripts, models, and so on. The packed output is a build product of the source; editing source without repacking has no effect on a running server.
- **You upgrade to a server revision whose engine expects a newer cache.** Repack from source with that revision's tooling as part of the upgrade.

> [!WARNING]
>
> **Pack with the matching `goscape-cli` version**
>
> The cache layout is coupled to the engine. Pack with the `goscape-cli` built from the **same revision** as your `goscape` server binary — the two are built together (`make all`). A cache packed by a mismatched tool version can be served or read incorrectly.

> [!NOTE]
>
> **In-process rebuild is a development tool**
>
> The world module can also repack from `world.content_path` at runtime via the `::rebuild` admin command, but that requires `world.content_path` to be set and is a development convenience, not the operational packing path. Production deployments serve a cache packed with `make pack`.
