# goscape

A Go rewrite of the [Lost City](https://github.com/LostCityRS) TypeScript
RuneScape server ([Engine-TS](https://github.com/LostCityRS/Engine-TS)),
compatible with the Lost City Java client.

This repository hosts **one Go port per game revision, one branch per
revision**. `main` carries no engine code — only the cross-revision
documentation below, the tooling for the documentation site, and a Docker Compose
setup to try goscape with.

Because `main` holds no Go code, the module resolves per revision rather than
from the default branch — `go install github.com/zsrv/goscape/cmd/goscape@rev-291`
(or any other `rev-N`), not `@latest`.
The module path still names the account this repository was in before it moved to
the `goscape` organization; GitHub sends Go on to where it is now.

What does not depend on the revision (the logins, the account portal, the
website, the APIs, the friend lists) is a module of its own, which every branch
imports: [goscape-services](https://github.com/goscape/goscape-services).

For the people who run a server there is an admin portal, a program of its own:
[goscape-admin](https://github.com/goscape/goscape-admin).

To try all of it on your own machine, with nothing but Docker, go to
[`compose`](compose/README.md). For Kubernetes there is a
[Helm chart](https://github.com/goscape/helm-charts).

How to contribute, including which branch to target and the porting rules that
govern engine changes: [`CONTRIBUTING.md`](CONTRIBUTING.md). Security policy,
including which listeners are safe to expose: [`SECURITY.md`](SECURITY.md).
Third-party attribution: [`NOTICE`](NOTICE).

## Branch model

Every `rev-N` branch is a **complete port** of that game revision. The branches form a lineage: each is cut from the nearest prior
revision branch and carries the upstream delta forward.

| Branch | Contents |
|---|---|
| `main` | This docs hub: cross-revision references, porting lessons, and the docs-site tooling |
| `rev-225` | Complete revision-225 port — the original branch; every later branch descends from it |
| `rev-244` | Complete revision-244 port, cut from `rev-225` — `@2004scape/rsbuf` bumps to `244.1.0` |
| `rev-245.2` | Complete revision-245.2 port, cut from `rev-244` — reverts two 244-only commits; no toolchain change |
| `rev-254` | Complete revision-254 port, cut from `rev-245.2` — `@2004scape/rsbuf` `254.1.0` widens NPC ids to 14 bits |
| `rev-274` | Complete revision-274 port, cut from `rev-254` — rsbuf and rsmod-pathfinder are internalised into Engine-TS |
| `rev-289` | Complete revision-289 port, cut from `rev-274` — every packet has a new number, locs that show as another one by a variable, teams |
| `rev-291` | Complete revision-291 port, cut from `rev-289` — npcs that show as another one by a variable, and the Slayer skill; no packet changed; the newest revision |

Since December 2026 upstream runs the engine of its 274 branch on every
revision, and so do these branches: each carries `rev-274`'s code, less what its
revision does not have, plus what only it has. All of them use the same compiler
(RuneScriptTS `0.9.8`).

To port a further revision, branch `rev-N` from the nearest prior revision
branch and apply the upstream delta — see the "Future revisions" recipe in
[`REFERENCES.md`](REFERENCES.md) and the porting workflow in
[`PORTING-LESSONS.md`](PORTING-LESSONS.md).

## Files on this branch

- [`REFERENCES.md`](REFERENCES.md) — the upstream reference repos + commits
  each revision was ported from. Treat it like a lockfile.
- [`PORTING-LESSONS.md`](PORTING-LESSONS.md) — durable TS→Go porting
  knowledge that applies across revisions. Read it before starting a new
  revision.
- [`compose/`](compose/README.md) — the whole of goscape with Docker Compose, for
  any revision, to try it out.

Revision-specific docs (architecture, build/run, the deviation tracker) live
on each revision branch: see `README.md`, `CLAUDE.md`, `docs/PORTING.md`, and
`docs/PORTING-CLOSED.md` on any `rev-N` branch.

## Documentation site

A versioned documentation site is built from this branch. It publishes one
documentation set per game revision — all seven, `rev-225` through `rev-291`
(the newest, served as `latest`) — behind a single **version switcher**. The
cross-revision files above (`REFERENCES.md`, `PORTING-LESSONS.md`) are injected
into it verbatim, and each revision's item/NPC/location/command tables are
generated from that revision's own content tree and packed cache.

Build and preview it locally with Python:

```bash
# one-time: create the virtualenv and install the toolchain (zensical, mike, pytest)
python -m venv .venv && .venv/bin/pip install -r requirements.txt
export PATH="$PWD/.venv/bin:$PATH"

# regenerate the per-revision generated pages — only when a pin changes.
# Needs Go, and goscape, goscape-client and Content (see tools/docsgen/paths.py).
python -m tools.docsgen

# assemble + publish every revision as a mike version, newest set as `latest`
python tools/build.py all

# preview the versioned site in a browser
mike serve
```

The full contributor walkthrough — engine build/test alongside this docs
workflow — is the site's own Contributor's Guide
(`docs/contributor/dev-setup.md`).
