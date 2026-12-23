"""Extract game commands: Go cheat ladder (with each command's gate) +
RuneScript debugprocs."""
import re
from dataclasses import dataclass
from pathlib import Path

from .render import GENERATED

_CASE = re.compile(r'^[ \t]*case\b([^\n]*):[ \t]*$', re.M)
_STR = re.compile(r'"([^"]+)"')
_DEBUGPROC = re.compile(r"^\[debugproc,\s*([A-Za-z0-9_]+)\]", re.M)
# The cheat-name dispatch switches. The server has keyed them on `parts[0]`
# and, later, on `cmd`; both spellings are accepted so the page does not go
# empty on a rename again (render_commands_page's caller also has a floor
# for the engine commands alone).
_SWITCH_CMD = re.compile(r"\bswitch\s+(?:cmd|parts\[0\])\s*\{")
_IF = re.compile(r"^[ \t]*if\b([^\n]*)\{[ \t]*$", re.M)
_LEVEL = re.compile(r"\bstaffModLevel\s*>=\s*(\d+)")
_PRODUCTION = re.compile(r"(!?)\s*[\w.]*\bNodeProduction\b")
_ARM_PRODUCTION = re.compile(r"^if\s+(!?)\s*[\w.]*\bNodeProduction\s*\{$")
_DEBUGPROC_CALL = "debugprocScriptName("

# World gates.
ANY, PRODUCTION, DEVELOPMENT = "any", "production", "development"


@dataclass(frozen=True, order=True)
class Cheat:
    """One engine command and what it takes to run it.

    level: the minimum staff level, or 0 when no staff check guards it.
    world: ANY, PRODUCTION (only with world.node_production on) or
    DEVELOPMENT (only with it off).
    """
    name: str
    level: int = 0
    world: str = ANY


def extract_func(src: str, name: str) -> str:
    marker = f") {name}("
    start = src.find(marker)
    if start == -1:
        # Fallback: a top-level function with no receiver (e.g.
        # `func handleClientCheat(p *Player, payload []byte) error {`)
        # has no ") name(" — it's "func name(" directly. rev-274's
        # handleClientCheat is registered via a gameHandlers map dispatch
        # table rather than a method on a receiver type, so it takes this
        # branch.
        marker = f"\nfunc {name}("
        start = src.index(marker)
    # start + 1: for the bare-function fallback, `marker` itself begins with
    # "\nfunc ", so searching from `start` would immediately re-match the
    # marker's own leading newline and yield an empty slice.
    end = src.find("\nfunc ", start + 1)
    return src[start:end if end != -1 else len(src)]


def strip_go(src: str) -> str:
    """Blank out comments and the contents of string and rune literals,
    keeping every offset and newline. What is left is safe to count braces
    in and to match statements against: the cheat handler's comments quote
    TypeScript, braces included."""
    out = list(src)
    i, n = 0, len(src)

    def blank(a: int, b: int) -> None:
        for k in range(a, b):
            if out[k] != "\n":
                out[k] = " "

    while i < n:
        c = src[i]
        if src.startswith("//", i):
            j = src.find("\n", i)
            j = n if j == -1 else j
            blank(i, j)
            i = j
        elif src.startswith("/*", i):
            j = src.find("*/", i + 2)
            j = n if j == -1 else j + 2
            blank(i, j)
            i = j
        elif c == "`":
            j = src.find("`", i + 1)
            j = n if j == -1 else j
            blank(i + 1, j)
            i = j + 1
        elif c in "\"'":
            j = i + 1
            while j < n and src[j] != c and src[j] != "\n":
                j += 2 if src[j] == "\\" else 1
            blank(i + 1, min(j, n))
            i = j + 1
        else:
            i += 1
    return "".join(out)


def _block_end(code: str, open_brace_idx: int) -> int:
    """Index just past the '}' matching the '{' at open_brace_idx. `code`
    must already be stripped (strip_go)."""
    depth = 0
    for j in range(open_brace_idx, len(code)):
        if code[j] == "{":
            depth += 1
        elif code[j] == "}":
            depth -= 1
            if depth == 0:
                return j + 1
    return len(code)


def _guard(code: str, pos: int) -> tuple[int, str]:
    """The staff level and world gate that the `if` statements around `pos`
    demand: every `if ... {` whose block contains pos, combined."""
    level, world = 0, ANY
    for m in _IF.finditer(code):
        if m.start() >= pos:
            break
        open_idx = code.rindex("{", m.start(), m.end())
        if _block_end(code, open_idx) <= pos:
            continue
        cond = m.group(1)
        for lv in _LEVEL.findall(cond):
            level = max(level, int(lv))
        for neg in _PRODUCTION.findall(cond):
            world = DEVELOPMENT if neg else PRODUCTION
    return level, world


def _arm_world(arm: str) -> str:
    """The world gate a case arm puts on itself, from its first statement:

        if !cfg.NodeProduction { break }      -> production only
        if cfg.NodeProduction { <whole arm> } -> production only

    `arm` is stripped code. Anything else is no gate.
    """
    lines = [ln.strip() for ln in arm.split("\n")]
    lines = [ln for ln in lines if ln]
    if not lines:
        return ANY
    m = _ARM_PRODUCTION.match(lines[0])
    if not m:
        return ANY
    if m.group(1):  # negated: must leave the arm at once
        nxt = lines[1] if len(lines) > 1 else ""
        return PRODUCTION if nxt == "break" or nxt.startswith("return") else ANY
    # Positive: a gate only when the block is the whole arm.
    open_idx = arm.index("{")
    return PRODUCTION if not arm[_block_end(arm, open_idx):].strip() else ANY


def parse_go_cheat_gates(src: str) -> list[Cheat]:
    """Every engine command in handleClientCheat with its gate.

    Only `case` labels that are direct children of a cheat-name switch count.
    Some arms (e.g. "setvis") hold a nested switch on an argument
    (`switch sub[0] { case "0": ... }`) whose labels are argument values, not
    command names.
    """
    body = extract_func(src, "handleClientCheat")
    code = strip_go(body)
    found: dict[str, Cheat] = {}
    for sw in _SWITCH_CMD.finditer(code):
        open_idx = sw.end() - 1
        end = _block_end(code, open_idx)
        level, world = _guard(code, sw.start())
        # Direct children: depth 1 counted from the switch's own '{'.
        arms = [
            m for m in _CASE.finditer(code, open_idx, end)
            if code.count("{", open_idx, m.start()) - code.count("}", open_idx, m.start()) == 1
        ]
        for k, m in enumerate(arms):
            arm_end = arms[k + 1].start() if k + 1 < len(arms) else end - 1
            arm_world = _arm_world(code[m.end():arm_end])
            # The labels are string literals, blanked in `code`: read them
            # from the source at the same offsets.
            for name in _STR.findall(body[m.start():m.end()]):
                found[name] = Cheat(name, level, arm_world if arm_world != ANY else world)
    return sorted(found.values())


def parse_go_cheats(src: str) -> list[str]:
    """The engine command names, sorted."""
    return [c.name for c in parse_go_cheat_gates(src)]


def parse_debugproc_gate(src: str) -> tuple[int, str] | None:
    """The gate on running a script command, i.e. the `if` statements around
    the handler's debugproc dispatch. None when the handler has none."""
    body = extract_func(src, "handleClientCheat")
    pos = body.find(_DEBUGPROC_CALL)
    if pos == -1:
        return None
    return _guard(strip_go(body), pos)


def scan_debugprocs(content_dir: Path) -> list[str]:
    names: set[str] = set()
    for p in sorted(content_dir.rglob("*.rs2")):
        names.update(_DEBUGPROC.findall(p.read_text(errors="replace")))
    return sorted(names)


_LEVEL_NAMES = {2: "moderator", 3: "administrator", 4: "developer"}
_WORLD_CELLS = {
    ANY: "any",
    PRODUCTION: "production only",
    DEVELOPMENT: "development only",
}


def _level_cell(level: int) -> str:
    if level <= 0:
        return "none"
    name = _LEVEL_NAMES.get(level)
    return f"{level} ({name})" if name else str(level)


def _gate_sentence(level: int, world: str) -> str:
    who = "any player" if level <= 0 else f"staff level {level} or higher"
    where = {
        ANY: "on any world",
        PRODUCTION: "on a production world only",
        DEVELOPMENT: "on a development world only",
    }[world]
    return f"{who}, {where}"


def render_commands_page(cheats: list[Cheat], debugprocs: list[str],
                         out: Path, debugproc_gate: tuple[int, str] | None = None) -> int:
    if debugproc_gate is None:
        script_gate = "The engine's cheat handler decides who may run them."
    else:
        script_gate = f"They can be run by {_gate_sentence(*debugproc_gate)}."
    lines = [
        GENERATED, "",
        "# Commands", "",
        "## Engine cheat commands", "",
        "Built into the server engine (`modules/world/handlers_game.go`).",
        "Each needs a minimum **staff level** on the account that types it; a",
        "command typed without it does nothing. Some also depend on the",
        "**world**: a *production* world is one started with",
        "`world.node_production: true`, a *development* world one started",
        "without it (the default).", "",
        "| Command | Staff level | World |", "|---|---|---|",
        *[f"| `::{c.name}` | {_level_cell(c.level)} | {_WORLD_CELLS[c.world]} |" for c in cheats],
        "",
        "## Script commands (debugprocs)", "",
        "Defined in RuneScript content as `[debugproc,name]`. Invoked with the",
        "debugproc prefix (default `~`, configurable via",
        "`world.node_debugproc_char`).",
        script_gate, "",
        "| Command |", "|---|",
        *[f"| `~{d}` |" for d in debugprocs],
        "",
    ]
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text("\n".join(lines))
    return len(cheats) + len(debugprocs)
