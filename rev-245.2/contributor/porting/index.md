# Porting a new revision

This page turns the branch model into an ordered recipe. It operationalizes the "Future revisions" section of the [References & pins](<https://goscape.github.io/goscape/rev-245.2/contributor/references-pins/index.md>) lockfile and the porting workflow in the [Porting lessons](<https://goscape.github.io/goscape/rev-245.2/contributor/porting-lessons/index.md>) (§2), adds the audit that follows every port, and ends with the step that most recipes forget: adding the new revision to **this documentation site**. Read the [Porting lessons](<https://goscape.github.io/goscape/rev-245.2/contributor/porting-lessons/index.md>) in full first — the per-step rules below assume its philosophy (§1) and its TS→Go gotcha catalogue (§3).

The core identity is simple: **the Go port of revision *N* is the Go port of revision *N−1* plus the translated Engine-TS delta.** That makes porting a branch operation, not a rewrite.

## Engine steps

1. **Branch `rev-N` from the nearest prior revision branch.** Cut the new branch from the closest existing revision (for the current lineage that is the tip of the chain in the [Branch model](<https://goscape.github.io/goscape/rev-245.2/contributor/branches/index.md>)). The port inherits everything already translated; you are only responsible for the delta.
2. **Look up the prior revision's pinned Engine-TS commit** in [References & pins](<https://goscape.github.io/goscape/rev-245.2/contributor/references-pins/index.md>), then **diff the primary reference across the gap**:

```bash
git -C Engine-TS diff <prev-commit>..<new-commit>
```

That diff is your **work list** — every changed TS region is a region you must translate. (Where the upstream branches share history, this cross-pin diff is the real, minimal delta; the pins page notes the merge-base for each gap.)

1. **Translate each TS change into the corresponding Go region**, applying the gotcha rules from the [Porting lessons](<https://goscape.github.io/goscape/rev-245.2/contributor/porting-lessons/index.md>) §3 (identity `uid`-vs-`slot` discipline, shared-handler/base-class fixes landing in both Go forks, tick-order fidelity, the protected-access invariant, pack determinism, and so on). The Go branch diff should correspond change-for-change to the TS diff — that correspondence is your audit:

```bash
git diff rev-<N-1> rev-N   # should mirror the Engine-TS diff, region for region
```

1. **Bump the Content and compiler pins together with the engine.** The pack pipeline is byte-parity-checked against the cache the upstream meta-repo packs, so the engine, the Content tree, and the RuneScript compiler move as a set. Every revision's engine bundles RuneScriptTS (the pins page records the version), so check which version the new pin depends on and re-verify the compiler's output and the cache version byte against it.
2. **Record the new reference commits** in `REFERENCES.md` under a new `## rev-N` section — the Engine-TS, Content, Client-Java, and compiler pins, plus a note documenting the lineage (which branch it was cut from, the merge-base, and any toolchain swap). Because branch names move, **the commit hash is the pin**; record the full hash, not just the branch name.
3. **Keep the engine on the branch.** Do not share engine code across revision branches — each revision is an independent faithful translation and must be free to diverge with its upstream. Copy-and-adapt rather than extract-and-share. The services around the game (goscape-services) are the exception: they know no revision, and a new branch imports them as they are.
4. **Carry the deviation tracker forward.** `docs/PORTING.md` rows that still apply travel with the new branch; close rows using the closure shapes defined there (FIXED / EXCEPTION-DOCUMENTED / NO-DIVERGENCE / NOT-A-GAP), and move closed rows to `docs/PORTING-CLOSED.md`. Any accepted divergence keeps its in-code `PORTING-EXCEPTION (<row-id>, <short>)` marker.
5. **Pass the verification gate.** Build (`CGO_ENABLED=0 go build -trimpath ./...`), `go vet ./...`, `go test ./...`, and `go test -race` on touched packages. Confirm byte parity for the boundaries (ISAAC, RSA, opcodes, bzip2, CRC, wordenc, collision) and byte-diff the pack output against the upstream-packed cache when the pack pipeline changed. Pin the TS-correct contract of each fix with a test — see the [Porting lessons](<https://goscape.github.io/goscape/rev-245.2/contributor/porting-lessons/index.md>) §5.

## Audit step

Translating the diff is the port. The audit is a second, separate pass over the same code, done after the port builds and its tests pass, with one question only: **does each Go function do what its TS function does?** It has found real differences on every revision it was run on, in code whose tests were green. Do it before the documentation step, and do the same on the client side (`goscape-client` against Client-Java) when the client is ported.

**Scope.** For a new revision the scope is the diffed code: every Go region the port touched (`git diff rev-<N-1> rev-N`) and every TS region in the upstream diff, whether or not you believe it needed a change. Add to that the pack pipeline if the diff touched it, and every tracker row that says *deferred*, *not ported* or *exception* for a region the new pin changed — the reason recorded for the old pin may no longer hold.

**Method.** A side-by-side function walk, line by line: the Go function open next to its TS function, read together from the first statement to the last.

- Compare the code, not its size. Matching instruction counts or matching function lists prove nothing.
- Do not trust a comment that says something is "done elsewhere", "handled by the caller" or "what TS does". Go to the place it names and read it. Such comments are the first suspects ([Porting lessons](<https://goscape.github.io/goscape/rev-245.2/contributor/porting-lessons/index.md>) §3, "Trust nothing that isn't the TS source").
- For each function, check in particular: the order of the operations and of the packets written; every condition, including whether a bound is `<` or `<=`; the numeric behaviour (truncation, wrap-around, signedness, what an unreadable argument becomes); the defaults for arguments that are absent; every early return; and what happens on the error path — TS throwing is not the same as TS returning.
- A test that passes is not evidence either: a test can pin the bug it was written around.

**Record.** Write every difference down as you find it, before fixing anything, in two lists: *confirmed* (you can show Go and TS disagree) and *unconfirmed* (they look different, and you have not shown it yet). Work the unconfirmed list first, by writing the test or by asking the running reference, until every entry is either confirmed or struck.

**Decide.** The default for a confirmed difference is to match TS, also where TS looks wrong: the aim is the behaviour of the original game, which is what upstream reproduces. The exceptions are the differences that protect the server or a player's data — a crash, a corrupted stream, a lost save. A difference that stays is an `EXCEPTION-DOCUMENTED` row in `docs/PORTING.md` with an in-code `PORTING-EXCEPTION` marker; one that is fixed is a `FIXED` row.

**Fix, most serious first.** Each fix comes with a test that pins the TS behaviour, and the test has to be shown to catch the defect: take the fix out, watch the test fail, put it back. Where the behaviour is a matter of bytes or numbers, do not derive the expected values by reading TS — record them from the running reference. Two mechanisms exist for that: tests that run only when the reference checkout is given (`GOSCAPE_REF<N>_DIR=<...>/engine go test ./...`), and fixtures written by a small script run inside the TS engine and committed with it (for example `modules/world/testdata/packetlimits/gen.ts` and its `expected.json`).

**Sweep the other revisions.** A difference found in a function that exists on other revision branches is a question for each of them. Open the same function there, against *that* branch's pin, and fix it in the form that pin has — the pins differ, and a fix that is right for one is a new difference on another.

**Close.** Run the whole gate again on every branch you touched — plain, with the reference given, and with the race detector — and leave the tracker saying, for each entry, what was found and what was done about it.

## Documentation step

A revision is not fully ported until it appears on this site. The docs build is data-driven from one file, so the sequence is short (run it from the docs worktree root, with the venv on `PATH` — see [Dev environment](<https://goscape.github.io/goscape/rev-245.2/contributor/dev-setup/index.md>)):

1. **Add the revision to `tools/docsgen/revisions.toml`.** Append the revision to the `order` list (and update `latest` if it is now the newest), then add a `[revisions.<N>]` table giving its `branch` and `unpack_revision`. (Both `docsgen` and `build.py` read this file.) The content comes from the revision's section of `REFERENCES.md`, so that has to be there by now.
2. **Regenerate the overlay pages with docsgen:**

```bash
python -m tools.docsgen --revision <N>     # generates overlays/rev-<N>/…
python -m tools.docsgen --revision all     # or refresh every rev + comparison table
```

This packs the pinned content, unpacks it again and writes the revision's item, NPC, location, varp, commands, music, and places pages under `overlays/rev-<N>/`, plus the navigation fragment `build.py` needs.

1. **Add the mike version and rebuild the site.** `tools/build.py all` assembles every revision (injecting the updated `REFERENCES.md` and `PORTING-LESSONS.md` as the pins and lessons pages automatically), deploys each as a mike version, and sets the newest as the `latest` default:

```bash
python tools/build.py assemble --revision <N>          # stage just the new rev
zensical build -f .build/rev-<N>/mkdocs.yml            # build it in isolation
python tools/build.py all                              # deploy every rev as a mike version
```

Because `REFERENCES.md` is injected verbatim into the site at assemble time, updating it in step 5 of the engine steps above is also what publishes the new revision's pins to the [References & pins](<https://goscape.github.io/goscape/rev-245.2/contributor/references-pins/index.md>) page — there is no separate page to edit.

1. **Name it where the revisions are listed.** The tables in `README.md`, `CONTRIBUTING.md`, `SECURITY.md`, the [home page](<https://goscape.github.io/goscape/rev-245.2/index.md>), the [Branch model](<https://goscape.github.io/goscape/rev-245.2/contributor/branches/index.md>) and the [Revision comparison](<https://goscape.github.io/goscape/rev-245.2/player/revision-comparison/index.md>), and the two workflows on `main`: `docs.yml` builds each revision's site and `vulnerabilities.yml` scans each branch once a day.
