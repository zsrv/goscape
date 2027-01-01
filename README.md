# goscape

A Go rewrite of the [Lost City](https://github.com/LostCityRS) TypeScript RuneScape server
([Engine-TS](https://github.com/LostCityRS/Engine-TS)), targeting wire-protocol
**revision 225** and compatible with the Lost City Java client.

The server is self-contained: login, friends, account and hiscore persist to a central
database — SQLite by default, or PostgreSQL via `database.backend` — and the ondemand
(HTTP) and world (TCP)
modules are plain network listeners. With the default SQLite backend, **no external
services are required to run it**.

## Modules

The binary is module-targeted (Grafana dskit-style service lifecycle; see `pkg/dskit/`):

| Target     | What it runs                                  |
|------------|-----------------------------------------------|
| `ondemand` | HTTP OnDemand server (client cache delivery)  |
| `world`    | TCP game server (RS2 protocol, rev 225)       |
| `login`    | gRPC login service (central DB-backed)        |
| `friends`  | friends/private-message server (central DB)   |
| `account`  | player portal (server-rendered web app) + AccountService gRPC |
| `hiscore`  | read-only public hiscores JSON API            |
| `feed`     | public event feed: level-ups as they happen, for other software |
| `playerdata` | what a player lets other people's software see of them: their experience history |
| `website`  | the game's website: news, hiscores, players online |
| `developer` | developer portal: people register the software they write for the APIs |
| `all`      | all of the above (default)                    |

Select with `--target` or `target:` in the config file. A target also pulls in the
modules it depends on (`world` → `login`, `friends`; `ondemand` → `world`), and a module
runs only when it is in that set **and** its own `enable:` is `true` (all default to
`false`). A world-only host pointing at a remote login server therefore needs
`login.enable` and `friends.enable` left false, not just `target: world`. Configuration follows a layered
precedence: defaults → config file → CLI flags. Verify a config without
starting: `--config.verify`. Every option is documented at its default in
`examples/full-config-reference.yaml`.

`account`, `hiscore`, `feed`, `playerdata`, `website` and `developer` are **goscape extensions** — Engine-TS
has no counterpart for them, so they sit outside the TS fidelity ledger (see `docs/PORTING.md`).
All ship disabled (`enable: false`) and are inert until switched on:

- **`account`** (`modules/account/`) introduces a portal account as a container for
  game characters: registration with email verification, third-party identity linking,
  a configurable character-creation gate (default: a verified email address, a linked
  Discord identity or manual approval), role-gated admin pages, and the `AccountService` gRPC surface consumed by
  the login module and `goscape-cli account`. Game login only delegates to it once
  `login.auth_mode: account` (with `login.account_grpc_address`) is set; the default
  `local` mode preserves the standalone login behaviour. Defaults: portal on
  `127.0.0.1:8081`, gRPC on `127.0.0.1:2006`; `account.public_url` is required.
- **`hiscore`** (`modules/hiscore/`) serves the `hiscore`/`hiscore_large` tables that
  `modules/login` writes on logout — it never writes. Responses are ETag'd and
  `Cache-Control`'d, offset and cursor paged, and filter staff and banned accounts at
  read time as well as write time. It can be used without credentials; software
  registered in the developer portal sends a token and has a limit of its own, and
  `/test/v1` serves the same API with made-up players. Default listener `127.0.0.1:8082`. Endpoints,
  parameters and rate-limit knobs are documented in the Administrator's Guide's
  Hiscores API page on the docs site (source: `main:docs/admin/hiscores-api.md`).
- **`feed`** (`modules/feed/`) tells other people's software what happens in the game: that
  a player has reached a new level, and that one was deleted. It is a list and a live
  stream (Server-Sent Events), kept for 7 days, and every request needs a token of
  software that was given access in the developer portal; `/test/v1` has made-up events.
  Players can keep a character out of it. The worlds report to the login service, which
  writes it to the central database, so it needs neither Kafka nor `telemetry`. With
  `feed.webhooks.enable` it is also sent to the addresses that teams set up in the
  developer portal, signed as [Standard Webhooks](https://www.standardwebhooks.com) has it. Default
  listener `127.0.0.1:8086`. Its contract is `modules/feed/openapi.yaml`; operators read
  the Event feed page on the docs site (source: `main:docs/admin/event-feed.md`).
- **`playerdata`** (`modules/playerdata/`) shows other people's software what is a player's
  own, once that player has agreed: how much experience one of their characters gained,
  hour by hour, up to a year back. The software sends the player to the account portal,
  where they pick the character (OAuth 2.0 authorization code grant with PKCE), and they
  can end it there at any time. Before that an administrator has to have looked at the
  software. The history is written by the login service while this module runs;
  `/test/v1` has made-up players. Default listener `127.0.0.1:8087`. Its contract is
  `modules/playerdata/openapi.yaml`; operators read the Player data page on the docs
  site (source: `main:docs/admin/player-data.md`).
- **`website`** (`modules/website/`) is the game's website: news from a directory of
  Markdown files, hiscores, and how many players are online. It has no accounts and
  writes nothing; with `website.portal.url` set, people log in at the account portal and
  the website shows who they are. Default listener `127.0.0.1:8084`;
  `website.public_url` is required.
- **`developer`** (`modules/developer/`) is the developer portal: people log in with
  their portal account (two-factor login with an authenticator app is required), work
  alone or in teams, and register apps, each with credentials for testing and for
  production. An app exchanges them for a token at the account portal
  (`/oidc/token`). The site documents the APIs, gives out access (at once, or after an
  administrator's review: `developer.apis`), and shows each app's usage. Administrators
  retire a version of an API there: it is announced with its last day, in every reply and
  by mail to the teams that use it, and answers nothing from then on. Default listener
  `127.0.0.1:8085`; `developer.public_url` and `developer.portal.url` are required.

## Quick start

Requirements: Go ≥ 1.27.

```bash
# Build the server and the command line tool into bin/ (`make help` lists
# everything there is)
make

# Fetch the game content this branch is made for (data/src/, see content.lock)
# and pack it (data/pack/ — the server's config/script/map cache). Build
# verification is on by default, as in Engine-TS, and only that content passes
# it; pack anything else with PACK_FLAGS=--verify=false.
make content pack

# Run with the bundled example config
CGO_ENABLED=0 go run -trimpath ./cmd/goscape --config.file examples/bundled/goscape.yaml
```

See `examples/bundled/README.md` for the example config, ports, and data locations, and
`examples/bundled/scripts/fake-login.sh` for a one-shot login smoke test (needs `grpcurl`).
For the complete set of tunables, see `examples/full-config-reference.yaml`.

## From a release

Each [release](https://github.com/goscape/goscape/releases) has an archive for Linux,
macOS, Windows and FreeBSD with both programs, the example configurations and what else
the server looks for. The game's content is Lost City's and is not in it. In the unpacked
folder, fetch the commit that `content.lock` names, pack it, and start the server:

```bash
git clone https://github.com/LostCityRS/Content data/src
git -C data/src checkout "$(sed -n 's/^commit *= *//p' content.lock)"
./goscape-cli pack
./goscape --config.file examples/bundled/goscape.yaml
```

`THIRD_PARTY_NOTICES` has the licences of what is built into the programs, and
`sbom.spdx.json` lists it for software. Archives and images are signed by GitHub as built
by this repository's release workflow:

```bash
gh attestation verify goscape-rev225-v1.0.0-linux-amd64.tar.gz --repo goscape/goscape
gh attestation verify oci://ghcr.io/goscape/goscape:rev225 --repo goscape/goscape
```

## From a release

Each [release](https://github.com/goscape/goscape/releases) has an archive for Linux,
macOS, Windows and FreeBSD with both programs, the example configurations and what else
the server looks for. The game's content is Lost City's and is not in it. In the unpacked
folder, fetch the commit that `content.lock` names, pack it, and start the server:

```bash
git clone https://github.com/LostCityRS/Content data/src
git -C data/src checkout "$(sed -n 's/^commit *= *//p' content.lock)"
./goscape-cli pack
./goscape --config.file examples/bundled/goscape.yaml
```

`THIRD_PARTY_NOTICES` has the licences of what is built into the programs, and
`sbom.spdx.json` lists it for software. Archives and images are signed by GitHub as built
by this repository's release workflow:

```bash
gh attestation verify goscape-rev225-v1.0.0-linux-amd64.tar.gz --repo goscape/goscape
gh attestation verify oci://ghcr.io/goscape/goscape:rev225 --repo goscape/goscape
```

## Container image

Every release is also an image for amd64 and arm64, with the game files in it:
`ghcr.io/goscape/goscape:<release>`, and `ghcr.io/goscape/goscape:rev225` for the
newest of this revision. It needs a config file in which the listeners are on `0.0.0.0`
rather than `127.0.0.1`, and the `cache_path` of `ondemand` and of `world` is
`/usr/share/goscape/pack`:

```bash
docker run -v "$PWD/goscape.yaml:/etc/goscape/goscape.yaml:ro" -p 8080:8080 -p 43594:43594 \
  ghcr.io/goscape/goscape:rev225 --config.file=/etc/goscape/goscape.yaml
```

There is no shell in it. For a health check, the server can ask the one that runs whether
it is ready: `goscape --config.file=/etc/goscape/goscape.yaml --health` (it needs
`admin.listen` in the config file, say `127.0.0.1:9095`).

There is no shell in it. For a health check, the server can ask the one that runs whether
it is ready: `goscape --config.file=/etc/goscape/goscape.yaml --health` (it needs
`admin.listen` in the config file, say `127.0.0.1:9095`).

`make content goscape-image` builds it from a checkout, with podman, or with docker if you
add `OCI=docker`.

## CLI

`goscape-cli` is the one-shot operational sibling of the daemon:

- `pack` — build server-side packs (configs + compiled RuneScript)
- `compile` — run the RuneScript compiler on a single source file
- `jag` — inspect a `.jag` archive (list | extract | dump)
- `smoke-pack` — run all PackAll stages best-effort and report per-stage outcomes
- `worldmap` — build `mapview/worldmap.jag` from packed map output
- `items` — write the items of a packed cache as JSON
- `packets` — write the packets of this revision's game protocol as JSON
- `rsa` — generate or inspect RSA login keys (gen | info)
- `backup` — copy the database and the players' saves while the server runs
- `restore` — put such a copy back while the server is stopped
- `account` — administer portal accounts (search | show | approve | disable |
  unlink | reset-password | …)

## Tests

```bash
go test ./...     # or: make test
make lint         # the linters; `make help` lists the other checks
```

The suite is green out of the box. Tests that exercise the world server's `Reload`
pipeline need the packed game cache (`data/pack/`, generated by `goscape-cli pack`) and
skip automatically when it isn't present.

## Development notes

- `docs/PORTING.md` and `docs/PORTING-CLOSED.md` track the port's parity work against the TS
  reference; `docs/superpowers/audits/` holds the function-level parity audits.
- Binary I/O lives in `pkg/io/` (`packet` RS2 buffers, `protocol` opcodes/framing,
  `isaac` cipher); the RuneScript toolchain in `pkg/pack/`.
- The hiscores read API is documented for operators on the docs site
  (`main:docs/admin/hiscores-api.md`); its design spec is
  `docs/superpowers/specs/2026-08-19-hiscore-api-design.md`, and the account
  module's is `docs/superpowers/specs/2026-07-19-account-management-design.md`.
- `CLAUDE.md` documents the architecture (module system, networking, service lifecycle)
  in more detail.

## Contributing

goscape is a port: each `rev-N` branch reproduces Engine-TS's behaviour at one
wire-protocol revision, so a change that improves on the reference usually needs
a documented reason. [`CONTRIBUTING.md`](CONTRIBUTING.md) covers which branch to
target, how to record a deliberate divergence in `docs/PORTING.md`, and the
checks to run before opening a pull request.

## Security

`login`, `friends` and `account` speak gRPC with no authentication between them —
they assume a trusted network — while `world`, `ondemand`, `hiscore`, `feed`, `playerdata`,
the account portal, the website and the developer portal are the listeners meant to face players. Every module binds
`127.0.0.1` by default. [`SECURITY.md`](SECURITY.md) has the full trust model,
the known weak defaults (including the public built-in login RSA key), and how to
report a vulnerability.

## License

MIT — see [LICENSE](LICENSE). goscape is a from-scratch Go port of Lost City's MIT-licensed
Engine-TS; see [`NOTICE`](NOTICE) for upstream attributions
(including the `pkg/dskit` port of Grafana's Apache-2.0 dskit).
