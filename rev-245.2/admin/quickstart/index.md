# Quick start

This page gets a single-process goscape server running on your own machine in a few minutes, using the bundled example configuration. If you have not yet read what the server is and how its parts fit together, start with the [Administrator's Guide overview](<https://goscape.github.io/goscape/rev-245.2/admin/index.md>); for production layouts see [Deployment scenarios](<https://goscape.github.io/goscape/rev-245.2/admin/deployment/index.md>), and for how configuration itself works see [Configuration](<https://goscape.github.io/goscape/rev-245.2/admin/configuration/index.md>).

## The short way: Docker

With Docker you need nothing else, not even the game's files. This starts all of goscape at once: the game and a client for it in the browser, the account portal, the website, the developer portal, the APIs, a database, and a mailbox that every mail ends up in.

```bash
git clone https://github.com/goscape/goscape.git
cd goscape/compose
docker compose up -d
```

Then open [http://localhost:8084](<http://localhost:8084>). It is for trying things out on your own machine, and its [README](<https://github.com/goscape/goscape/blob/main/compose/README.md>) says how to play, how to pick a game revision (`REVISION` in the file `.env`), and how to run code of your own in it.

The rest of this page is about running the server without Docker, from its source.

## Before you start

You need three things:

- **Go 1.27 or newer.** goscape is compiled from source with the Go toolchain. The minimum version is the one named in the project's `go.mod` (`go 1.27`); an older toolchain refuses to build the module.
- **A packed game cache.** The `ondemand` module serves the game cache to connecting clients, and the `world` module reads map data from it. Both read it from `./data/pack` by default. `make content pack` fetches the game's files for the revision and packs them — the [Operations runbook](<https://goscape.github.io/goscape/rev-245.2/admin/operations/index.md>) covers packing in detail.
- **(Optional) `grpcurl`.** The login smoke-test script below uses it to trigger a single login without a game client.

## Start the bundled server

The repository ships a minimal "run everything" preset at `examples/bundled/goscape.yaml`. From the repository root, run:

```bash
CGO_ENABLED=0 go run -trimpath ./cmd/goscape \
  --config.file examples/bundled/goscape.yaml
```

A few notes on that command:

- `--config.file` names the configuration file to load. **There is no default config path — this flag is always required.**
- `CGO_ENABLED=0` produces a pure-Go build with no C dependencies, and `-trimpath` removes local filesystem paths from the binary. Both are optional for a quick local run but match how release binaries are built.

The bundled preset is self-contained: the `login`, `friends` and `hiscore` modules persist to a local SQLite database file, so **no external services (no separate database server) are required** to run it.

## What the bundled preset starts

The bundled file sets `target: all`, so a single process runs the whole game server. (`all` also covers the `account`, `feed`, `playerdata`, `website` and `developer` modules, but those stay off: their `enable` key defaults to `false` and the bundled file does not set it.) It opens the following network listeners:

| Port | Module | Protocol | What it is for |
| --- | --- | --- | --- |
| 8080 | `ondemand` | HTTP | Serves the game cache to connecting clients. |
| 43594 | `world` | TCP | Carries live gameplay; this is the port a game client connects to. |
| 2004 | `login` | gRPC | Authenticates players; consumed by the `world` module. |
| 2005 | `friends` | gRPC | Friends list and private messaging; consumed by the `world` module. |
| 8082 | `hiscore` | HTTP | Read-only public hiscores JSON API. |

Only the OnDemand port (8080) and the login port (2004) are set explicitly in the bundled file; the world port (43594, the classic RuneScape game port), the friends port (2005) and the hiscores port (8082) come from built-in defaults because the bundled file does not override them. Every port and bind address is configurable — see [Configuration](<https://goscape.github.io/goscape/rev-245.2/admin/configuration/index.md>) and the [Config reference](<https://goscape.github.io/goscape/rev-245.2/admin/config-reference/index.md>).

On first run the server creates its state under a local `data` directory: `data/goscape.db` (the SQLite database) and `data/players/` (player save files). The overview page describes the [data layout](<https://goscape.github.io/goscape/rev-245.2/admin/index.md#data-layout>) in full.

> [!WARNING]
>
> **Everybody who logs in is a developer**
>
> The bundled preset leaves `world.node_production` at its default, `false`, and then **every** player gets staff level 4, the developer commands included. That is what you want on your own machine. Set it to `true` before other people can reach the world — see [Before you let other people in](<https://goscape.github.io/goscape/rev-245.2/admin/deployment/index.md#before-you-let-other-people-in>).

## Verify a config before booting

You can validate a configuration file — check that every key is understood and every value is legal — without starting the server:

```bash
go run ./cmd/goscape \
  --config.file examples/bundled/goscape.yaml \
  --config.verify=true
```

The process loads and validates the config, prints any problems, and exits: `0` if the config is valid, non-zero if it is not. Nothing binds a port.

> [!WARNING]
>
> **`--config.verify` is a value flag: the `=true` is required**
>
> Write `--config.verify=true`, not a bare `--config.verify`. The bare form is rejected before the server starts with:
>
> ```text
> flag needs an argument: -config.verify
> ```
>
> The same rule applies to `--config.expand-env=true`. See [Configuration](<https://goscape.github.io/goscape/rev-245.2/admin/configuration/index.md#meta-flags-are-value-flags>) for the full set of meta-flags.

## Connecting a client

The Java game client reaches a running server through two of the listeners above: it fetches the game cache and the world bootstrap from the OnDemand HTTP server (port 8080), then connects to the world's TCP port (43594) for gameplay. Point the client's host at the machine running goscape. With the bundled preset every listener binds to `127.0.0.1`, so the client must run on the same machine; change the listen addresses (see the [Config reference](<https://goscape.github.io/goscape/rev-245.2/admin/config-reference/index.md>)) to accept connections from elsewhere.

To confirm the login service is answering without a full client, run the bundled smoke-test script, which sends one login request through `grpcurl`:

```bash
bash examples/bundled/scripts/fake-login.sh
```

It targets `localhost:2004` (the login gRPC port) by default and, with the bundled `auto_register: true` setting, creates the demo account on first use.

## Stopping the server

Press `Ctrl-C` (or send `SIGTERM`). A single signal handler at the top of the process asks every module to shut down in reverse dependency order — dependents stop before the modules they depend on; there is no partial, half-running state left behind. The [service lifecycle](<https://goscape.github.io/goscape/rev-245.2/admin/index.md#service-lifecycle>) section of the overview explains what happens during shutdown.
