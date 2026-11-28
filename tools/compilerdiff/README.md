# compilerdiff — goscape's script compiler against the one this pin bundles

Engine-TS at this pin (e1dea19f, revision 225) compiles the content's scripts
with `@lostcityrs/runescript` 0.9.4. `compilerdiff` runs that compiler and
goscape's over the same one-file sources and compares what each makes of
them:

- the **verdict**: accept, reject, or throw (an `Error` leaving
  `CompileServerScript`);
- for a rejected source, **everything the diagnostics handler printed**: each
  diagnostic's line, column, kind and text, and the two lines that show the
  place. Of syntax errors only the position of the first is held to: the
  wording of a syntax error and how the parser goes on after one are the
  parser generator's (ANTLR's);
- for a throw, **the message**;
- for an accepted source, the **warnings** printed and the **scripts
  written**: each read back (id, name, lookup key, parameter types, local and
  argument counts, line table, every instruction, switch tables) and its bytes
  digested, but for the source path (see "The source path" below).

A goscape panic or hang is a difference whatever the reference does.

The reference runs unmodified: `refrun.ts` is copied into a private directory
of links into the reference checkout and calls Engine-TS's own
`runServerCompiler` (`tools/pack/Compiler.ts`). Nothing is written under the
reference checkout, and nothing in `go test ./...` needs it.

## Setup

You need the Engine-TS checkout at the pin with `node_modules` installed and
its content packed (`data/pack`), the content checkout beside it
(`<engine>/../content`), bun, and Go.

```bash
export GOSCAPE_REF225_DIR=<the reference engine directory>
export GOSCAPE_COMPILERDIFF_DIR=<a private scratch directory>   # or -work <dir>
go build -o compilerdiff ./tools/compilerdiff                    # run it from the repository root
```

The scratch directory must be on a file system that lists a directory's
files in an order `compilerdiff` can arrange to be name order (tmpfs and btrfs
are; it checks and says so if not): the reference compiler reads
`scripts/` in directory order, goscape in name order, and the harness's tree
holds `engine.rs2` and the source, `t.rs2`.

## Commands

```bash
compilerdiff batch -seed 7 -n 10000          # generate 10,000 sources, run both compilers, compare
compilerdiff cmp -d <work>/batch-7.txt       # the differing sources: the lines only one side has
compilerdiff cmp -v -class CODE <vectors>    # ... the source and both results in full, one class
compilerdiff one a.rs2 b.rs2                 # both compilers over single sources, printed
compilerdiff content                         # the whole reference content against the reference pack
compilerdiff gen -seed 7 -n 500 -o x.txt     # only generate;   ref x.txt / go x.txt / cmp x.txt  run the steps
```

`batch` exits 1 when a source differs and prints the classes:

| class | meaning |
|---|---|
| `VERDICT ref=… go=…` | one accepts what the other rejects or throws on |
| `SYNTAX-POS` | the first syntax error is somewhere else |
| `DIAG` | another diagnostic differs |
| `THROW-TEXT` | both throw, with another message |
| `WARN` | both accept, with other diagnostics printed |
| `CODE` | both accept, the decoded scripts differ |
| `RAW` | the decoded scripts are equal and their bytes are not |
| `GO-PANIC`, `GO-HANG` | goscape panicked (a Go runtime error), or did not come back within a minute or within 6 GB |
| `REF-FAILED` | the reference did not come back, or its process died |

A vectors file is records of `### <label>`, the source, `=== `; a result file
(`.ref`, `.go`) is records of `### <label>`, `=== <verdict>`, the lines. Both
are plain text.

Each compiler runs in several processes (`-j`, default the number of CPUs up
to 16), each with a tree of its own; a process that stops writing for a minute
is killed and the source it was on recorded as `hang`, one that dies as
`crash`, and the rest goes on. goscape's workers are copies of `compilerdiff`
itself with their address space capped at 6 GB. The reference compiler ends a
rejected compile with `process.exit(1)`; `refrun.ts` catches that so one bun
process serves many sources. `ref -isolate` runs one process per source
instead: the first 6,725 sources of the committed fixture were made that
way, and the two ways give the same results.

## The generator

`gen` walks the grammar of runescript 0.9.4 (`RuneScriptParser.g4`,
`RuneScriptLexer.g4`): every statement alternative (block, return, if / else,
while, switch, declaration, array declaration, assignment to locals, array
elements and game variables, one or several at once, expression statement,
empty statement) and every expression alternative (parenthesis, calc with the
arithmetic operators, command call, star command call, proc call, jump, local,
array element, game variable, constant, each literal, joined string with tags
and interpolated expressions, bare identifier), in procs, labels, queue /
timer / softtimer / walktrigger scripts and every trigger's scripts, with the
subject the trigger's subject mode wants. Where a value of some type is
wanted it picks what the pin's symbols give of that type: the commands of the
reference `engine.rs2` by signature (keeping, three times in four, to the
commands whose pointers the script's trigger provides), every type name the
compiler registers, the names of the reference `pack/*.pack` tables, the
packed configs' variables, params and table columns, the content's constants,
and the procs of the same source. Names include the grammar's odd identifiers
(`if`, `default`, `true`, `0x1f`, `1_2_3`, `def_int`, …).

A batch mixes six kinds, the letter being part of each label
(`g<seed>-<kind><index>`):

| kind | sources |
|---|---|
| `v` | as generated |
| `t` | one token changed (to a mark, keyword, literal or another token of the source), dropped, duplicated, or swapped with the next |
| `w` | an expression of another type in one position |
| `s` | the same tokens run together, pulled apart, or with a comment between two |
| `c` | a run of scripts from one file of the reference content, with the procs and labels they call |
| `m` | the same with one piece of text changed, dropped, duplicated or swapped |

`-kinds` sets the mix (a letter per kind, as often as it is to come). The same
seed, count and mix give the same sources. Generated sources are compiled on
a tree with every constant of the reference content (flavour `content`, named
in the file's first line); the fixture's sources on one with the fixture's
constants only (flavour `fixture`).

## The committed fixture

`pkg/pack/compiler/testdata/literals225` holds sources with what the reference
made of each (`vectors.txt`), and the cut of the reference's `pack/*.pack` and
`engine.rs2` those sources name. `TestLiteralVectors_ReferenceCompiler` holds
goscape to it without the reference; `TestLiteralVectors_ReferenceTree` on the
whole reference tree when `GOSCAPE_REF225_DIR` is set.

The fixture's sources are their own record: the lists that first wrote them
were scratch scripts. To check or renew what the reference makes of them, or
to add sources:

```bash
cp pkg/pack/compiler/testdata/literals225/vectors.txt $GOSCAPE_COMPILERDIFF_DIR/fix.txt
# append records (`### label`, the source, `=== `) to fix.txt to add sources
compilerdiff ref $GOSCAPE_COMPILERDIFF_DIR/fix.txt          # the reference over every source
compilerdiff fixture $GOSCAPE_COMPILERDIFF_DIR/fix.txt      # rewrite the fixture from fix.txt.ref
git diff --stat pkg/pack/compiler/testdata/literals225      # nothing, if nothing was added
```

`fixture` writes `vectors.txt`, cuts `pack/` and `scripts/engine.rs2` to the
names the sources use, and marks ` tree` the vectors whose result goscape
only reaches with the packed configs of the whole tree (a variable's or a
param's type, a table's columns, which inventories are protected).
`extract <vectors> <label>...` copies sources of a batch into a file of
fixture flavour to add them — their constants must be among the fixture's
(`scripts/literals.constant`), since the reference's verdict is taken on the
fixture's tree.

## The source path

A compiled script carries the path of its source file. The reference writes
the path as the compiler walked it (`<cwd>/../content/scripts/...`, an
absolute path of the machine that packed); goscape writes it relative to the
scripts directory, in slash form, so a pack does not depend on where it was
built. Engine-TS uses the path's file name only (`ScriptFile.fileName`, in
error messages). `compilerdiff` compares the file name and digests the other
bytes.

## What is not compared

- the wording of syntax errors, and syntax errors after a file's first;
- sources of several files: the order in which the reference reads files is
  the file system's directory order, goscape's is name order (which script
  of two with one name is the duplicate, and the order of diagnostics across
  files, follow from it);
- the JS5 writer (`writer.js5`), which Engine-TS at this pin does not use.
