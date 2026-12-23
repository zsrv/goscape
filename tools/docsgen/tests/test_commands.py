from tools.docsgen.commands import extract_func, parse_go_cheats, scan_debugprocs

GO_SRC = '''
package world

func (c *client) handlePacket(op int) {
\tswitch op {
\tcase 1:
\t\tc.doThing("not_a_cheat")
\t}
}

func (c *client) handleClientCheat(text string) {
\tswitch parts[0] {
\tcase "tele":
\t\tc.tele()
\tcase "give", "givemany":
\t\tc.give()
\tcase "setstat":
\t\tc.setStat()
\t}
}

func (c *client) other() {
\tswitch x {
\tcase "not_in_cheat_func":
\t}
}
'''


def test_extract_func_bounds():
    body = extract_func(GO_SRC, "handleClientCheat")
    assert "tele" in body
    assert "not_in_cheat_func" not in body
    assert "not_a_cheat" not in body


def test_parse_go_cheats():
    assert parse_go_cheats(GO_SRC) == ["give", "givemany", "setstat", "tele"]


# rev-274's real handleClientCheat is a bare package-level function (no
# receiver), so extract_func must take its "\nfunc name(" fallback path.
# It also nests a `switch sub[0] { case "0": ... }` inside the "setvis"
# cheat arm — those numeric labels are argument values, not commands.
GO_SRC_BARE = '''
package world

func handlePacket(p *Player, op int) {
\tswitch op {
\tcase 1:
\t\tp.doThing("not_a_cheat")
\t}
}

func handleClientCheat(p *Player, payload []byte) error {
\tif p.staffModLevel >= 4 {
\t\tswitch parts[0] {
\t\tcase "tele":
\t\t\tp.tele()
\t\tcase "setvis":
\t\t\tswitch sub[0] {
\t\t\tcase "0":
\t\t\t\tp.setVis(0)
\t\t\tcase "1", "2":
\t\t\t\tp.setVis(1)
\t\t\t}
\t\tcase "after_nested":
\t\t\tp.afterNested()
\t\t}
\t}
\tswitch parts[0] {
\tcase "say":
\t\tp.say()
\t}
\treturn nil
}

func other(p *Player) {
\tswitch x {
\tcase "not_in_cheat_func":
\t}
}
'''


def test_extract_func_bare_function_fallback():
    body = extract_func(GO_SRC_BARE, "handleClientCheat")
    assert "tele" in body
    assert "not_a_cheat" not in body
    assert "not_in_cheat_func" not in body


def test_extract_func_bare_function_at_eof():
    src = GO_SRC_BARE[:GO_SRC_BARE.index("\nfunc other")] + "\n"
    body = extract_func(src, "handleClientCheat")
    assert "tele" in body
    assert "return nil" in body


def test_parse_go_cheats_excludes_nested_switch_labels():
    cheats = parse_go_cheats(GO_SRC_BARE)
    # Numeric labels from the nested `switch sub[0]` must not leak in...
    assert "0" not in cheats
    assert "1" not in cheats
    assert "2" not in cheats
    # ...and a case arm AFTER the nested switch must still be captured
    # (pins the brace-depth bookkeeping across the nested block).
    assert cheats == ["after_nested", "say", "setvis", "tele"]


def test_scan_debugprocs(tmp_path):
    (tmp_path / "a.rs2").write_text("[debugproc,coords]\nmes(coord);\n")
    sub = tmp_path / "sub"
    sub.mkdir()
    (sub / "b.rs2").write_text("[if_button,x]\n\n[debugproc,fly]\n")
    assert scan_debugprocs(tmp_path) == ["coords", "fly"]


# --- gates -----------------------------------------------------------------

from tools.docsgen.commands import (  # noqa: E402
    ANY, DEVELOPMENT, PRODUCTION, Cheat, parse_debugproc_gate,
    parse_go_cheat_gates, render_commands_page, strip_go,
)

# The shape of today's handler: the dispatch switches are keyed on `cmd`,
# each sits in an `if` that names the staff level, single arms add a
# production check, and the comments quote TypeScript — braces and all.
GO_SRC_GATED = '''
package world

func handleClientCheat(p *Player, payload []byte) (bool, error) {
\tcmd := parts[0]
\t// TS: `if (!Environment.NODE_PRODUCTION && player.staffModLevel >= 4) {`
\tif !p.client.server.cfg.NodeProduction && p.staffModLevel >= 4 {
\t\tif scriptName, ok := debugprocScriptName(cmd, "~"); ok {
\t\t\treturn p.run(scriptName), nil
\t\t}
\t\tswitch cmd {
\t\tcase "fly":
\t\t\tp.fly()
\t\tcase "reload":
\t\t\tp.reload()
\t\t}
\t}
\tif p.staffModLevel >= 3 {
\t\tswitch cmd {
\t\tcase "reboot":
\t\t\t// Production-only. TS: `} else if (cmd === 'reboot' && NODE_PRODUCTION) {`
\t\t\tif p.client.server.cfg.NodeProduction {
\t\t\t\tp.reboot()
\t\t\t}
\t\tcase "teleother":
\t\t\t// production-only via the outer arm selector
\t\t\tif !p.client.server.cfg.NodeProduction {
\t\t\t\tbreak
\t\t\t}
\t\t\tp.teleOther("{not a block}")
\t\tcase "give", "givemany":
\t\t\tp.give()
\t\tcase "halfgated":
\t\t\tif p.client.server.cfg.NodeProduction {
\t\t\t\tp.extra()
\t\t\t}
\t\t\tp.always()
\t\tcase "setvis":
\t\t\tswitch sub[0] {
\t\t\tcase "0":
\t\t\t\tp.setVis(0)
\t\t\t}
\t\t}
\t}
\tif p.staffModLevel >= 2 {
\t\tswitch cmd {
\t\tcase "tele":
\t\t\tp.tele()
\t\tcase "ban":
\t\t\tif !p.client.server.cfg.NodeProduction {
\t\t\t\treturn false, nil
\t\t\t}
\t\t\tp.ban()
\t\t}
\t}
\treturn true, nil
}
'''


def test_strip_go_keeps_offsets_and_blanks_comments_and_strings():
    src = 'a := "x{y}" // if z {\nb := `{`\nc := \'{\' /* } */ + 1\n'
    out = strip_go(src)
    assert len(out) == len(src)
    assert out.count("\n") == src.count("\n")
    assert "{" not in out and "}" not in out
    assert out.startswith('a := "    " ')
    assert "+ 1" in out


def test_parse_go_cheat_gates_reads_level_and_world():
    got = {c.name: (c.level, c.world) for c in parse_go_cheat_gates(GO_SRC_GATED)}
    assert got == {
        "fly": (4, DEVELOPMENT),
        "reload": (4, DEVELOPMENT),
        "reboot": (3, PRODUCTION),      # `if NodeProduction { whole arm }`
        "teleother": (3, PRODUCTION),   # `if !NodeProduction { break }`
        "give": (3, ANY),
        "givemany": (3, ANY),
        # the production block is not the whole arm: no gate on the command
        "halfgated": (3, ANY),
        "setvis": (3, ANY),
        "tele": (2, ANY),
        "ban": (2, PRODUCTION),         # `if !NodeProduction { return ... }`
    }


def test_parse_go_cheats_accepts_the_cmd_spelling():
    # The server renamed the switch variable from parts[0] to cmd; a parser
    # that only knew the first spelling found no engine command at all.
    assert parse_go_cheats(GO_SRC_GATED) == [
        "ban", "fly", "give", "givemany", "halfgated", "reboot", "reload",
        "setvis", "tele", "teleother",
    ]


def test_parse_go_cheat_gates_without_a_guard():
    got = {c.name: (c.level, c.world) for c in parse_go_cheat_gates(GO_SRC)}
    assert got == {n: (0, ANY) for n in ("give", "givemany", "setstat", "tele")}


def test_parse_debugproc_gate():
    assert parse_debugproc_gate(GO_SRC_GATED) == (4, DEVELOPMENT)
    assert parse_debugproc_gate(GO_SRC) is None


def test_render_commands_page_shows_the_gates(tmp_path):
    out = tmp_path / "player" / "commands.md"
    n = render_commands_page(
        [Cheat("ban", 2, PRODUCTION), Cheat("fly", 4, DEVELOPMENT), Cheat("give", 3, ANY)],
        ["coords"], out, (4, DEVELOPMENT),
    )
    text = out.read_text()
    assert n == 4
    assert "| Command | Staff level | World |" in text
    assert "| `::ban` | 2 (moderator) | production only |" in text
    assert "| `::fly` | 4 (developer) | development only |" in text
    assert "| `::give` | 3 (administrator) | any |" in text
    assert "staff level 4 or higher, on a development world only" in text
    assert "| `~coords` |" in text
    assert "world.node_debugproc_char" in text


def test_render_commands_page_without_a_debugproc_gate(tmp_path):
    out = tmp_path / "commands.md"
    render_commands_page([Cheat("tele")], [], out)
    text = out.read_text()
    assert "| `::tele` | none | any |" in text
    assert "The engine's cheat handler decides who may run them." in text
