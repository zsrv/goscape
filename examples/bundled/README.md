# Bundled example config

The goscape game server is self-contained: the `login`, `friends` and `hiscore`
modules persist to one local SQLite central database, and the `ondemand` (HTTP)
and `world` (TCP) modules are plain network listeners. **No external services
are required to run it.**

## Quick start

Requirements: Go ≥ 1.27, and a packed game in `data/pack` (`make content pack`).

```bash
CGO_ENABLED=0 go run -trimpath ./cmd/goscape \
  --config.file examples/bundled/goscape.yaml          # start the server

bash examples/bundled/scripts/fake-login.sh            # trigger one login (needs grpcurl)
```

`goscape.yaml` here is a minimal preset (ondemand / login / friends / world /
hiscore). It runs `target: all`, which also covers the `account`, `feed`,
`playerdata`, `website` and `developer` modules, but they stay off because their
`enable` defaults to false — enable one by adding its block (`account:`, …), with a
`public_url` for `account`, `website` and `developer`.
For the full set of options — every key at its default, with descriptions — see
`examples/full-config-reference.yaml`. Verify a config without starting the server:

```bash
go run ./cmd/goscape --config.file examples/bundled/goscape.yaml --config.verify
```

## Services & ports

| Port | Module | Notes |
|------|--------|-------|
| 8080 | ondemand | HTTP OnDemand server |
| 2004 | login  | gRPC login service |
| 2005 | friends | gRPC friends service |
| 8082 | hiscore | read-only hiscores JSON API (guide: docs site, Administrator's Guide → Hiscores API) |
| 43594 | world | TCP game server (port from world config) |

## Data

- `data/goscape.db` — the central SQLite database (created on first run; login, friends and hiscore are all clients of it)
- `data/players/` — player save files
