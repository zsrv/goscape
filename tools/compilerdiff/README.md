# compilerdiff — goscape's RuneScript compiler against the pinned jar

At this pin Engine-TS does not compile scripts itself: its packer runs
`java -jar RuneScriptCompiler.jar` (`tools/pack/PackAll.ts`). goscape's
compiler (`pkg/pack/compiler`) is held to that jar: the same verdict, the same
diagnostics, the same exception, the same `script.dat`. This tool runs both
over the same sources and reports where they differ. It made, and can make
again, the committed fixture `pkg/pack/compiler/testdata/vectors*/`.

Nothing here names a machine. The reference comes from the environment:

| variable | what |
| --- | --- |
| `GOSCAPE_REF245_DIR` | the reference `engine` directory at this branch's pin, with `RuneScriptCompiler.jar`, `data/symbols/*.sym` and `data/pack/` (a packed tree), and the content checkout beside it as `../content` — the variable the compiler's reference-gated tests use |
| `COMPILERDIFF_WORK` | a private work directory (or `-work`); batches and work areas are written there, nothing else |

`java` and `javac` are taken from `PATH` (the fixture was made under JDK 25).
Run the tool from the module root:

```sh
go run ./tools/compilerdiff batch -name g1 -seed 1 -n 10000     # generate, run both, compare, confirm
go run ./tools/compilerdiff fixture -check                      # the jar still reproduces the fixture
go run ./tools/compilerdiff one some.rs2                        # both compilers over one file
```

`batch` exits 0 when the two compilers agree on every source, 1 when they
differ, 2 on an error of the tool itself.

## The commands

| command | what it does | writes |
| --- | --- | --- |
| `gen -seed S -n N` | a batch of generated sources (below); `-dir D` instead takes the `*.rs2` files of a directory | `<work>/<name>.src.jsonl` |
| `run -side jar\|go\|both` | runs the compilers over a batch (`-in` another batch file or a fixture's `vectors.txt`; `-labels` a subset) | `<name>.jar.jsonl`, `<name>.go.jsonl` |
| `cmp` | compares the two sides, prints the differing sources by class | `<name>.diff.txt` |
| `confirm` | reruns the differing sources on the jar with one fresh JVM each | `<name>.fresh.jsonl` |
| `batch` | `gen`, `run`, `cmp`, `confirm` | all of the above |
| `fixture -check` | runs the jar over every vector of the committed fixture and compares the whole record | |
| `fixture -add F` / `-tree F` | appends sources of a batch to the fixture with the jar's result, cutting `pack/` and `scripts/engine.rs2` again / marks vectors that need the whole tree's symbols | the fixture |
| `show L…` / `one F…` | one source of a batch / one file: what each side made of it | |
| `index` | the `runescript.sym` the tool writes for each source (to check against `ts/index.ts`) | `<name>.index.jsonl` |

## How each side is run

**The jar** compiles in a work area laid out like the reference: a
`neptune.toml` naming one source directory (the reference's `engine.rs2`, by
link, and the case as `t.rs2`), the reference's `data/symbols/*.sym` by link,
and two symbol files of its own, written the way Engine-TS writes them:

* `constant.sym` from the constants (`tools/pack/CompilerSymbols.ts:22-48`):
  with `-constants ref` (the default for generated batches) the reference's
  own `constant.sym` and the fixture's `scripts/literals.constant`; with
  `-constants fixture` (what the fixture was made with) the latter alone;
* `runescript.sym` from the source's header lines, as `regenScriptPack` and
  `generateCompilerSymbols` number them starting from no `script.pack`
  (`tree.go`, `tsScriptIndex`). That is a port; `ts/index.ts` prints the same
  from the reference's own code under bun, and the two were RUN against each
  other over generated batches. Where Engine-TS cannot write the index — a
  `/*` it thinks is left open — the jar is never run and the verdict is
  `packfail` with Engine-TS's error.

`-jvm fresh` runs `java -jar RuneScriptCompiler.jar` once per source: the
reference itself, at about 1.6 CPU-seconds each. `-jvm driver` (the default)
keeps one JVM per worker and calls the jar's own `main()` once per source
(`java/Driver.java`); the only thing it changes in the jar's classes is that
`System.exit` throws. It is some ten times faster, and it is not a fresh
process, so: `fixture -check` passes in both modes, and `batch` reruns every
source it reports as differing with `-jvm fresh` (`confirm`) before anyone
acts on it. For a batch that is to count as clean, run it with `-jvm fresh`.

**goscape** is the real binary: `goscape-cli compile` (built from
`./cmd/goscape-cli` unless `-cli` names one) on a content tree of links to the
reference content's `pack/*.pack`, `engine.rs2` and constants, with
`--datapack-dir` the reference's `data/pack`. It starts without a
`script.pack`, as the model of the reference above does. Each run is under
`ulimit -v` and a 60 s limit: a hang or a Go panic is a class of its own
(`GO-HANG`, `GO-PANIC`) whatever the jar did.

## What is compared

`vectors/vectors.go`, `Compare` — shared with the fixture test:

* the verdict: `accept`, `reject` (an error diagnostic, exit 1), `throw` (the
  jar: an uncaught exception; goscape: the compile failed without an error
  diagnostic, the error carrying the exception's text), `packfail`;
* every diagnostic's file, line, column, kind and text, in order. Of a
  syntax error only the position is compared (the wording is ANTLR's), and
  the syntax errors after a file's first are left out (how a parser recovers
  is its own);
* with `-excerpts` (default on): the source line and the caret printed under
  each diagnostic;
* for a throw: the exception's class and message (`@1a2b3c` identity hashes
  written `@*`);
* for an accept: the emitted scripts, decoded, and with `-bytes` (default on)
  the bytes of `script.dat` and `script.idx`.

Not compared: the wording of syntax errors and the syntax errors after a
file's first; the Java stack trace under an exception; the script source path
recorded in `script.dat` (the jar records the absolute path, goscape the path
below the scripts directory — a deliberate difference, cut before the bytes
are compared).

## The generated sources

`gen` draws on the jar and the reference tree, not on a list of forms:

* `atn/parser.atn` is the parser grammar *of the jar*: the augmented
  transition network of its `RuneScriptParser` class, printed by
  `java/DumpAtn.java` (`atn/lexer.atn`: the lexer's). The **grammar walk**
  (`gen_atn.go`) derives sentences by a random walk through it and reports how
  many of the grammar's decision alternatives a batch took (all 118 below
  `scriptFile`, in any batch of a few hundred);
* `jar/tables.txt` is what the jar's compiler knows after `setup()`: every
  type name with its base type and options, every trigger with its subject
  mode, parameters, returns and pointers (`java/DumpCompiler.java`);
* the command declarations are the reference's `engine.rs2`, their pointer
  requirements its `commands.sym`, the names of every symbol type its
  `data/symbols/*.sym`.

A source's label is `<name>-<kind>-<number>`:

| kind | share | what |
| --- | --- | --- |
| `v` | 18 % | typed (`gen_typed.go`): scripts of every trigger kind, every statement and expression form, values of every type that has any, every declared command — meant to compile, held to the pointer rules |
| `u` | 11 % | the same, not held to the pointer rules: for the pointer checker |
| `t` | 11 % | the same with a wrong type in one position |
| `w` | 15 % | a grammar walk |
| `n` | 18 % | a typed source with one token changed, dropped, duplicated or swapped, one character changed, or the white space between two tokens changed (`gen_mutate.go`) |
| `m` | 7 % | a grammar walk, mutated the same way |
| `c` | 5 % | one to three scripts of the reference content, with a stub for every script they name |
| `x` | 15 % | the same, mutated |

The same seed gives the same batch.

`gen -pointers` writes a batch that is not random, for the pointer checker:
for every command with a pointer requirement in the reference's
`commands.sym` (plain form and dot form) and for reads and writes of `varp`
and `varn`, one source per way the requirement can be broken or met
(`gen_pointer.go`: `uninit`, `proc`, `label`, `chain`, `cycle`, `corrupt`,
`branch`, `set`, `cond`, `condelse`, `condfalse`, `condafter`, `proccorrupt`,
`procset`) — some 3,000 sources.

## The classes it found

Each class is a commit on this branch with a test, and a few small sources
in the fixture as `r-<class>-<n>` (every one RUN on the jar with a fresh JVM).

| vectors | the jar | goscape did |
| --- | --- | --- |
| `r-dbfc`, `q-l-dbf` | `db_find_with_count` / `db_find_refine_with_count` have no handler: plain commands without arguments | typed both with the db_find handler |
| `r-cr` | only `\n` ends a line; a lone `\r` is a column, and does not end a `//` comment | started a new line at `\r` (diagnostic positions, line tables) |
| (handler test) | the source line under a diagnostic is Java's (`\n`, `\r`, `\r\n` end a line; none after the last line end) | split at `\n`; an empty excerpt at the end of the file |
| `r-noid` | a script or command without an id: `IllegalStateException: Unable to find id for ServerScriptSymbol(…)` | left the script out of `script.dat` |
| (pack test) | Engine-TS: "… has an unclosed multi-line comment! Line: N" | its own wording |
| `r-hdr2` | a script's name is one identifier | joined several words |
| `r-trig` | a jump under an unknown trigger: `Property 'triggerType' should be initialized before get.` | the "not a valid trigger type" diagnostic |
| `r-trg` | the trigger table: `ai_walktrigger`, no `if_button1…d` | the later compiler's table |
| `r-ptrdot` | a command with one pointer list has it in its dot form too | no requirement for the dot form |
| `r-ptr` | the pointer checker's order of questions, jumps, and `StackOverflowError` on a cyclic hint chain | the later compiler's kept analysis |
| `r-zone` | mapzone / zone subjects: its texts, a `NumberFormatException` for a part that is no int | other texts, a diagnostic |
| `r-cond` | a comparison inside a comparison is an operand; generating it throws `not implemented: ConditionExpression` | "Condition is not valid." |
| `r-idcall` | a hex number, coord, `true`, `null`, `def_x`, `switch_x` before `(` names a command | a syntax error |
| `r-star2` | after `name*()` the second list is the call's arguments | kept the lists by their parentheses |
| `r-asg` | a statement is an assignment once `,` or `=` follows its first variable | fell back to an expression statement |
| `r-strnl` | a string that runs into a line end goes on in the next line | left the string |
| `r-aidx` | an array index is typed without a hint: `$a(^c)` is "Unable to infer type" | hinted it `int` |

## What still differs

The last two batches of 10,000 (seeds 31 and 32, every differing source
rerun with a fresh JVM) are not clean. What is left, per 10,000 generated
sources:

* about 9: the position of the first syntax error where ANTLR reports "no
  viable alternative" one or two tokens after the token a hand-written parser
  stops at (`name* >`, `.queue* *(`): the jar's position is where its
  adaptive prediction gives up, not the first token that cannot continue the
  sentence;
* about 6: the first syntax error is a lexer error ("token recognition error")
  that lies AFTER the parser's error in the text: the jar's lexer had already
  read that far ahead for the parser's prediction;
* about 2: a compiled script whose line table has one entry one instruction
  off, for a call written over two lines with a comment at the line end;
* about 1: a source without a single script — the jar's writer dies in
  `java.util.NoSuchElementException`; goscape writes header-only files (a
  recorded deviation, `JagFileScriptWriter.Close`).

All but the last are the parser generator's own behaviour: closing them for
good means running the jar's grammar the way ANTLR runs it (its prediction
and its token stream), not adding cases to a hand-written parser.

Not compared at all: the order of diagnostics ACROSS files (the jar walks a
directory in the order the file system lists it; goscape in name order), and
what the jar leaves on disk when its writer throws (a `script.dat` holding
the scripts written before the failure; goscape leaves the previous files —
a recorded deviation, `writePhase`).

## Regenerating the tool's tables

```sh
JAR=$GOSCAPE_REF245_DIR/RuneScriptCompiler.jar
javac -cp $JAR -d /tmp/cd tools/compilerdiff/java/DumpAtn.java tools/compilerdiff/java/DumpCompiler.java
java -cp $JAR:/tmp/cd DumpAtn parser > tools/compilerdiff/atn/parser.atn
java -cp $JAR:/tmp/cd DumpAtn lexer  > tools/compilerdiff/atn/lexer.atn
java -cp $JAR:/tmp/cd DumpCompiler $JAR $GOSCAPE_REF245_DIR/data/symbols > tools/compilerdiff/jar/tables.txt
```
