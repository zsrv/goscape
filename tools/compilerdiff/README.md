# compilerdiff — goscape's script compiler against the pinned one, source by source

Engine-TS compiles its content with the `@lostcityrs/runescript` release it
bundles; goscape ports that compiler to Go (`pkg/pack/compiler`). This tool
runs both over the same sources — one script file each, or a script file and
the `.macro` files beside it — and compares, for each source,

- the **verdict**: accepted, rejected with diagnostics, or ended by a thrown
  `Error`;
- every **diagnostic**: line, column, kind and text, in the order printed —
  the errors of a rejected source and the warnings of an accepted one;
- the text of a **throw**;
- the **scripts written**, decoded the way Engine-TS's `ScriptFile.decode`
  reads them (name, lookup key, parameter types, local and argument counts,
  line table, every instruction and operand, switch tables).

One thing is left out on purpose. A syntax error's wording and the syntax
errors that follow a file's first one are the parser generator's (ANTLR's
token names and error recovery; goscape's parser is written by hand): of the
syntax errors, only the position of the first is compared (and the `NOTE` that
says which macro it was expanded from).

The committed fixture `pkg/pack/compiler/testdata/literals<pin>` is this
tool's output — sources, the reference's results, and a cut of the reference
tree small enough to commit — and `go test ./pkg/pack/compiler` replays it
without the reference. The record format is described in
`pkg/pack/compiler/vectors`.

## What you need

- the Engine-TS checkout at the pin this branch ports, `node_modules`
  installed and its content packed (`data/pack`), with the content checkout it
  was packed from beside it as `../content`; its directory goes in the
  environment variable named in `pin.go` (`GOSCAPE_REF289_DIR` on rev-289,
  `GOSCAPE_REF254_DIR` on rev-254);
- the runtime that pin is developed on (`pin.go`: node ≥ 24 with the
  checkout's own `tsx` on rev-274 and rev-289, bun on rev-254);
- a private work directory: `-work <dir>` or `COMPILERDIFF_WORK`.

Nothing is written below the reference checkout: each worker runs the
reference from a directory of links into it (`ref.go`).

## Running

```bash
export GOSCAPE_REF289_DIR=<the reference engine directory>
export COMPILERDIFF_WORK=<a scratch directory>
go build -o "$COMPILERDIFF_WORK/compilerdiff" ./tools/compilerdiff   # run it from inside the repository
cd=$COMPILERDIFF_WORK/compilerdiff

$cd run -kind mix -seed 7 -n 10000     # a fresh batch: generate, run both, print the differences by class
$cd run -kind probes                    # the hand-written probes
$cd run -kind valid -seed 3 -n 500 -examples 3
$cd run -kind macro -seed 5 -n 10000    # sources with macros only
$cd run -in some-sources.txt -name mine # your own sources (### label / source records)

$cd fixture                             # is the committed fixture what the tool makes? (new sources only)
$cd fixture -all                        # the same, the reference rerun over every source
$cd fixture -write -add "$COMPILERDIFF_WORK/mix-7/ref.txt" -labels '^(g7-00012|m7-00345)$'
$cd content                             # compile the whole reference content with goscape; print the hashes
```

`run` keeps `sources.txt`, `ref.txt`, `go.txt` and `diff.txt` in
`<work>/<name>` (default name `<kind>-<seed>`). `gen`, `ref`, `go` and `cmp`
are the steps of `run` on their own.

A batch is a pure function of `-kind`, `-seed` and `-n`, and so is each
source of it: a label (`g7-00012`) is the kind's letter, the seed and the
source's number, and names that source for good — as long as the reference
content and this pin's tables, which the generator draws its names from, are
the same.

## The sources

`grammar.go` writes a source from the grammar of the pin's compiler
(`RuneScriptParser.g4` in the bundled runescript): scripts of every trigger
with the subject its trigger wants, parameter and return lists, every
statement (declaration, array declaration, assignment to one or several
variables, `if` / `else`, `while`, `switch_<type>`, `return`, block, empty,
expression) and every expression (literals of every lexer rule, locals, array
elements, `%` game variables, `^` constants, commands and their `.` forms,
`name*(…)(…)`, `~proc`, `@label`, `calc`, parentheses, joined strings with
tags and interpolations, conditions with `&` and `|`). Every expression is
written for the type its place wants, so most sources are valid; the names
come from the pin (`world.go`): the commands and their signatures from the
reference content's `engine.rs2`, the symbols of every kind from its name
tables and packed configs, the type and trigger names from the compiler's
tables.

| kind | letter | what |
|---|---|---|
| `valid` | `g` | a grammar source |
| `wrong` | `w` | a grammar source with one expression of another type than its place wants |
| `mutate` | `m` | a grammar source with one token replaced, dropped, written twice, swapped with the next, or one put in |
| `content` | `c` | a script of the reference content together with every script it refers to |
| `contentmut` | `d` | the same with one token mutation |
| `chars` | `h` | a grammar or content source with one character replaced, dropped or put in |
| `macro` | `x` | a grammar or content source with parts of it moved into macros, beside it the `.macro` files (`macrogen.go`) |
| `mix` | | all of the above (`gen.go`: `mix`; macro sources are 12%) |
| `probes` | `r-` | the hand-written sources of `probes.go` and `macroprobes.go` |
| `fixture` | | the committed fixture's sources |

**Macro sources.** A source goes on after a line `+++ <path>` with another file
of its tree, at that path below the scripts directory (`vectors.Files`):

```
### a-label
[proc,t]
#say("a");
+++ m.macro
#define say, x
mes(x);
#enddef
```

`macrogen.go` moves one to four parts of a source — whole lines, runs of
tokens, so statements, expressions, headers, halves of either — into macros,
turns some of the names in them into parameters, puts one macro through
another, and then mostly does one thing the macro pass has an answer to: a
wrong number of arguments, an unknown name, a macro that uses itself, a
definition written twice or not closed, a use in a string or a comment, other
line ends, a token or a character changed on either side.

About one source in thirty has its line ends turned into `\r\n` and about as
many (never a `valid` or `content` one) get a lone `\r`.

Of a mixed batch about 23% of the sources are accepted by the reference
(every `content` source, somewhat under half of the `valid` ones — a random
script is easily wrong about a pointer, a name's type or a comparison — and a
tenth to a sixth of the mutated ones); the rest are rejected, a few dozen in
10,000 end in a throw.

`probes.go` holds the hand-written sources, in groups by label: what a
generated batch turned up is pinned there from several sides (`r-cr-`
carriage returns, `r-ptr-` pointer diagnostics, `r-subj-` trigger subjects,
`r-idx-` array indexes, `r-star-` and `r-star-grp-` `name*(…)`, `r-syn-` and
`r-ord-` syntax errors and their order, `r-mac-` the macro pass, `r-lex-`
char literals and comments, `r-empty-` empty blocks, `r-db-`, `r-dump-`,
`r-param-` the commands typed from their arguments, `r-val-` `nothing` and
`unit` where a value is expected, `r-line-` line tables, `r-zone-` zone
subjects, `r-open-` a syntax error where the parser has two readings in hand,
`r-opt-` what the optimiser makes of a script).
`macroprobes.go` holds those with macro definitions: `r-md-use-` and
`r-md-notuse-` what a use is, `r-md-head-` macros in headers, `r-md-arity-`,
`r-md-name-`, `r-md-def-` the definition syntax, `r-md-param-`, `r-md-body-`
bodies and recursion, `r-md-files-` several macro files, `r-md-diag-` where
diagnostics are, `r-md-line-` line tables, `r-md-deep-` a macro nested as deep as a fresh
reference process takes.

## How the two compilers are run

**The reference** (`ref.go`, `ref/driver.ts`): Engine-TS's own
`tools/pack/script/Compiler.ts`, unmodified, on a content tree
made of links to the reference content's `pack/*.pack` name tables, its
`engine.rs2`, every `.constant` file of the content, the fixture's
`literals.constant`, the source as `t.rs2` (its other files, for that source
only, where it names them), and a `script.pack` numbering the source's scripts
as the pack step would — from the text as written, before any macro. The pack
step gathers the name tables and constants and hands them to a child process
that compiles; the driver does the gathering and runs the child's half. A
script header without its `]` has no name to number: the pack step stops there
with "Pack file has an empty name", the driver leaves it out so that the
compiler is asked. `-batch n` sets how many sources one
reference process compiles (default 100; what the compiler keeps
from one run for the next is removed between two). `-batch 1` gives every source a process of its own, which is how
the fixture was first made; `fixture -all` shows the two give the same
vectors, and `run` reruns every source the compilers disagree on in a process
of its own before counting it.

**goscape** (`gorun.go`): `runescript.Compile` with the symbols
`compiler.LoadCompilerSymbols` builds from the same tree and the reference's
packed configs, in copies of this program — one source at a time each, under
a 6 GB address-space limit and a one-minute watchdog — so that a source the
compiler hangs on, panics on or exhausts memory with is named (`hang`,
`panic`, `crash`) instead of ending the run. Any of those is a goscape bug
whatever the reference does.

## Reading the result

`run` and `cmp` print the differences grouped by class — which of the things
compared differs first, and the wording of the two diagnostics involved, with
positions, quoted names and numbers taken out — most frequent first, with the
labels and (`-examples n`) the sources and both results. No difference prints
`N sources compared, 0 differ`.

## What is not compared

- the wording of a syntax error, and the syntax errors after a file's first
  (see above);
- what macros can make the reference do without end: the generator writes no
  macros that grow (`pkg/pack/compiler/runescript/macro.go` says where each
  compiler gives up);
- trees of more than one script (diagnostics across files, the order of
  files);
- sources that do not end in a line end, or that hold a line starting with
  `### `, `=== ` or `+++ ` (the record format's limits);
- the compiler's feature switches (`features`): the pack step sets none;
- the `js5` writer.

## The fixture

`fixture -write` rebuilds `testdata/literals<pin>`: `vectors.txt`; `pack/`,
`scripts/engine.rs2` and `scripts/content.constant`, cut to the lines whose
name occurs in a source; and the `tree` marks — a vector is marked when
goscape gives the reference's result with the whole tree's symbols but not
with the cut, because it needs what only the packed configs know.
`TestLiteralVectors_ReferenceCompiler` replays the unmarked vectors anywhere;
`TestLiteralVectors_ReferenceTree` replays all of them when the reference is
there. After adding vectors, set `literalsCount` in
`pkg/pack/compiler/literals_ref_test.go`.
