# Dev environment

This page covers two workflows: building and testing the **engine** (a `rev-N` branch), and building this **documentation site** (the `main` branch on the docs worktree). They are independent — pick whichever you are working on.

## Engine: toolchain

The engine requires **Go 1.27 or newer** (`go.mod` declares `go 1.27`; the release images pin a patch release, `GO_VERSION` in the `Makefile`). No other toolchain is needed to build or test the server — the binary is statically linkable and its dependencies are pure Go.

Builds set `CGO_ENABLED=0` so the result is a static binary with no libc dependency:

```bash
# Run the server against the bundled example config
CGO_ENABLED=0 go run -trimpath ./cmd/goscape --config.file examples/bundled/goscape.yaml

# Build both binaries into bin/
make

# What else there is
make help
```

`make` produces two executables: `goscape` (the server daemon) and `goscape-cli`, the tools that work without a server: `pack`, `unpack`, `smoke-pack`, `compile`, `worldmap` and `jag` for the game's files, `items` and `packets` for what is in them and in the protocol, `rsa` for login keys, and `account` for the first administrator. `goscape-cli <command> --help` has the flags of each.

## Engine: tests

```bash
# Run the whole suite
go test ./...

# Run a single package / a single test
go test ./pkg/io/packet/... -run TestName

# Run the race detector on touched packages
go test -race ./...
```

The suite is green out of the box. Two things are worth knowing:

- **The race detector needs cgo.** `go test -race` requires `CGO_ENABLED=1` (the default), so it links against a C toolchain. The world tick loop is goroutine-heavy, so race coverage on packages you touch there is worth the cost.
- **Some tests need the packed cache.** Tests that exercise the world server's reload pipeline require `data/pack/` (produced by `goscape-cli pack`, below) and skip automatically when it is absent.

The full verification gate that porting work is held to — `CGO_ENABLED=0 go build -trimpath ./...`, `go vet ./...`, `go test ./...`, and `go test -race` on touched packages — is documented in the [Porting lessons](<https://goscape.github.io/goscape/rev-245.2/contributor/porting-lessons/index.md>) (§5, "Verification").

CI holds every revision branch to more, and all of it can be run locally, with the same versions of the same programs (`tools/tools.lock`), which `make` fetches:

- **`make lint`** looks for mistakes in the Go code, the shell scripts and the workflows; `make check-format` sees that nobody has to run `make format` after you.
- **`make check-notices`**: every module that is built in needs a licence text that can be passed on.
- **`make test-race`** and **`make fuzz`**, and with a checkout of Engine-TS beside it **`make reference`**, which compares goscape with it.
- In [goscape-services](<https://github.com/goscape/goscape-services>) also **`make proto-lint proto-breaking api-lint api-breaking`**, which hold the gRPC services, the events and the [public APIs](<https://goscape.github.io/goscape/rev-245.2/admin/hiscores-api/index.md>) to their rules, and say what would break software that uses them, and **`make check-generated-files`**, which sees that nobody has to run `make protos` after you.
- **No known vulnerability the code can reach.** `make vulncheck` runs [govulncheck](<https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck>) against the Go vulnerability database (it needs the network). It follows the call graph, so it reports a flaw only when goscape calls the affected function; a finding names the module to raise, or says the fix is a newer Go release. CI runs it on every push, and once a day for all revision branches, because a new advisory can arrive against code nobody has changed.
- **Third-party actions pinned by commit.** Every action a workflow uses is written as `owner/repo@<full commit hash> # vX.Y.Z`, never as `@v7`: a tag can be moved to other code by whoever controls the action, a commit cannot. A test fails on anything else (`go test ./cmd/goscape/app/ -run TestWorkflowActionsArePinnedByCommit`). To move to a newer version of an action, replace the hash and the comment together.

## Engine: packing the game cache

The server reads a **packed cache** (configs, compiled RuneScript, and maps) that `goscape-cli` builds from a Content source tree. `make pack` runs the packer:

```bash
make pack   # packs CACHE_SRC_DIR (data/src) → CACHE_OUT_DIR (data/pack)
```

The packer reads source content from `data/src` by default (`CACHE_SRC_DIR`), stages intermediate output under `data/raw` (`CACHE_RAW_DIR`), and writes the finished cache to `data/pack` (`CACHE_OUT_DIR`). goscape does **not** vendor the Content tree; `make content` fetches the commit that your revision is made for (`content.lock`) into `data/src`. If you have a checkout of the Content repo already, a symlink to it does as well:

```bash
# from the repo root; the checkout has to be at the commit in content.lock
[ -e data/src ] || ln -s /path/to/Content data/src
```

The same commits are on the [References & pins](<https://goscape.github.io/goscape/rev-245.2/contributor/references-pins/index.md>) page. `data/pack/` is what the OnDemand module serves to clients and what the world module reads maps from, so the same `make pack` output feeds both a running server and the cache-dependent tests.

## Docs site: toolchain

The documentation site is a separate build that lives on the `main` branch. It assembles a per-revision docs tree, renders it with [zensical](<https://github.com/zensical/zensical>), and publishes each revision as a versioned site with [mike](<https://github.com/squidfunk/mike>). Everything runs out of a Python virtual environment:

```bash
# from the docs worktree root, one time
python -m venv .venv
.venv/bin/pip install -r requirements.txt   # zensical, mike, pytest

# put the venv on PATH for the rest of your shell session
export PATH="$PWD/.venv/bin:$PATH"
```

`requirements.txt` names exact versions, because a new version of any of them can change what the same Markdown turns into. After pulling a change to it, run the `pip install` line again.

### Regenerating the generated pages (when a pin changes)

The per-revision **overlay** pages (item/NPC/location/varp lists, the commands reference, music, places, and the revision-comparison table) are generated from each revision's content by `tools/docsgen`, together with copies of the configuration reference and of `docs/RUNESCRIPT.md` from its branch. Re-run it when one of these changes — for example when a Content pin moves or a new revision is added:

```bash
python -m tools.docsgen --revision 291      # one revision
python -m tools.docsgen --revision all      # every revision + the comparison table
```

It needs Go and three repositories, `goscape`, `goscape-client` and Lost City's `Content`, and reads them with git:

- the **content** at the commit that the revision's section of `REFERENCES.md` names. A page is therefore always made from the pinned content, whatever is checked out;
- the **game cache** packed from that content by the revision's own `goscape-cli`;
- the **item icons** drawn from that cache by the revision's branch of `goscape-client`.

If the Content repository does not have a pinned commit, `docsgen` says so and stops: `git fetch` there first. `tools/docsgen/paths.py` says where it looks for the three and which variables name another place. All revisions take about a minute. Somebody who changes only the hand-written pages (under `docs/`) does not need any of this.

### Building and previewing the site

The build is a two-step loop: `tools/build.py assemble` stages a self-contained docs tree for one revision (copying `docs/`, applying that revision's overlay, injecting `REFERENCES.md`/`PORTING-LESSONS.md` as the pins and lessons pages, and rendering `mkdocs.yml` from the template), and then zensical renders it:

```bash
python tools/build.py assemble --revision 291
zensical build -f .build/rev-291/mkdocs.yml
```

The build fails on a broken link or anchor (`strict` in `mkdocs.yml.tmpl`) and on a page that uses a variable nobody has defined, so a clean build is the bar a docs change has to clear. CI on `main` builds every revision.

The first build fetches the fonts and scripts that the site brings with it, from Google Fonts and unpkg, and keeps them in `.build/cache` for the next ones. Delete that directory to get their current versions.

To build and publish **every** revision as a mike version — and set the newest one as the default `latest` alias — use the `all` subcommand, then preview the versioned set:

```bash
python tools/build.py all   # assemble + mike deploy every revision, set default
mike serve                  # preview the deployed versions locally
```

The revision set and which one is `latest` are defined by the `order` and `latest` keys in `tools/docsgen/revisions.toml`; adding a revision there is the first step of [Porting a new revision](<https://goscape.github.io/goscape/rev-245.2/contributor/porting/index.md>)'s documentation task.
