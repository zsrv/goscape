"""docsgen — generate per-revision overlay pages. Run from the worktree root."""
import argparse
import shutil
import sys
import tempfile
import tomllib
from pathlib import Path

from . import (
    commands, configtext, contenttree, families, icons, paths, snapshots, sources, unpack,
)
from .extras import parse_labels, render_music_page, render_places_page
from .render import GENERATED

ROOT = Path(__file__).resolve().parent.parent.parent
ALL_STEPS = ["icons", "unpack", "configs", "commands", "extras", "snapshots"]
CONFIG_STEPS = {"unpack", "configs"}
CONTENT_STEPS = CONFIG_STEPS | {"icons", "commands", "extras"}
FAMILY_DIRS = ("items", "npcs", "locs")

FLOOR_ITEMS = 1000
FLOOR_COMMANDS = 20
FLOOR_ENGINE_COMMANDS = 20

# Golden facts (id: debugname) per revision, gating icons.map_records's
# id-density mapping for the cache-backed revisions (see each rev's
# goscape-client cmd/icondump/testdata/icons<rev>/sample.json). Verified
# directly against each revision's content tree pack/obj.pack: knife and
# bronze_dagger happen to hold the SAME ids (946/1205) on every revision
# 244-291 — pinned per revision anyway, not shared, since a future revision
# could renumber either.
ICON_SPOT_CHECKS = {
    "244": {1205: "bronze_dagger", 946: "knife"},
    "245.2": {1205: "bronze_dagger", 946: "knife"},
    "254": {1205: "bronze_dagger", 946: "knife"},
    "274": {1205: "bronze_dagger", 946: "knife"},
    "289": {1205: "bronze_dagger", 946: "knife"},
    "291": {1205: "bronze_dagger", 946: "knife"},
}

# rev-225 (config_source = content-tree): records have no obj id, so the
# equivalent golden fact is checked the other way around — debugname ->
# expected id, against the inverted pack/obj.pack (icons.map_records_by_debugname).
# Same ids as every other revision.
ICON_SPOT_CHECKS_BY_NAME = {
    "225": {"bronze_dagger": 1205, "knife": 946},
}


def load() -> dict:
    with open(ROOT / "tools" / "docsgen" / "revisions.toml", "rb") as f:
        return tomllib.load(f)


def run_revision(rev: str, cfg: dict, steps: set[str]) -> dict[str, int]:
    overlay = ROOT / "overlays" / f"rev-{rev}"
    overlay.mkdir(parents=True, exist_ok=True)
    branch = cfg["branch"]
    counts: dict[str, int] = {}
    # A revision may source its config data from the content tree instead of a
    # cache unpack (rev-225, see revisions.toml).
    content_tree = cfg.get("config_source") == "content-tree"
    # Rendered icons are placed by the configs step, which knows the items'
    # names, so without it there is nothing to render them for.
    with_configs = bool(CONFIG_STEPS & steps)
    with_icons = with_configs and "icons" in steps
    if "icons" in steps and not with_configs:
        print(f"rev-{rev}: warning: the icons step does nothing without the "
              "configs step", file=sys.stderr)

    with tempfile.TemporaryDirectory(prefix=f"docsgen-{rev}-") as td:
        workdir = Path(td)
        content = None
        if CONTENT_STEPS & steps:
            pin = sources.content_pin(sources.REFERENCES.read_text(), rev)
            print(f"rev-{rev}: Content {pin[:9]}", file=sys.stderr)
            content = sources.export(paths.CONTENT_REPO, pin, workdir / "content")

        cli = packed = None
        if with_icons or (with_configs and not content_tree):
            src = sources.export(paths.GOSCAPE_REPO, branch, workdir / "goscape")
            cli = sources.go_build(src, "./cmd/goscape-cli", workdir / "goscape-cli")
            # The packer writes into the tree it packs (new ids go to pack/),
            # so it gets a copy: the pages speak of the content as it is.
            packed_from = shutil.copytree(content, workdir / "packing", symlinks=True)
            packed = sources.pack(
                cli, packed_from, src / "data" / "raw", workdir / "cache")

        if with_configs:
            generate_configs(rev, cfg, overlay, workdir, content, cli, packed,
                             content_tree, with_icons, counts)
        if "commands" in steps:
            generate_commands(rev, branch, overlay, content, counts)
        if "extras" in steps:
            counts["music"] = render_music_page(content, overlay / "player" / "music.md")
            labels_path = content / "maps" / "labels.txt"
            if not labels_path.is_file():
                raise SystemExit(f"rev-{rev}: the content has no maps/labels.txt")
            counts["places"] = render_places_page(
                parse_labels(labels_path.read_text(errors="replace")),
                overlay / "player" / "places.md",
            )
        if "snapshots" in steps:
            snapshots.write_snapshots(paths.GOSCAPE_REPO, branch, overlay)
    return counts


def generate_configs(rev: str, cfg: dict, overlay: Path, workdir: Path,
                     content: Path, cli: Path | None, packed: Path | None,
                     content_tree: bool, with_icons: bool,
                     counts: dict[str, int]) -> None:
    """The item, npc, location and varp pages, and the items' icons."""
    if content_tree:
        all_dir = contenttree.synthesize_all_dir(content, workdir / "all_dir")
    else:
        all_dir = unpack.run_unpack(cli, packed, cfg["unpack_revision"], workdir)

    # A page there is no longer enough for would stay on the site. (The icons
    # are looked after in icons.py.)
    for family in FAMILY_DIRS:
        for page in (overlay / "player" / family).glob("*.md"):
            page.unlink()

    icons_set = None
    if with_icons:
        client = sources.export(paths.CLIENT_REPO, cfg["branch"], workdir / "client")
        icondump = sources.go_build(client, "./cmd/icondump", workdir / "icondump")
        icons_out = workdir / "icons_rendered"
        icons_dir = overlay / "player" / "items" / "icons"
        # rev-225 has no client cache and takes -jag-dir instead of -cache.
        _rendered, _skipped, total = icons.render_icons(
            icondump, icons_out,
            **({"jag_dir": packed / "client"} if content_tree else {"cache_dir": packed}),
        )
        names = icons.load_obj_pack(content / "pack" / "obj.pack")
        if content_tree:
            # rev-225: content-tree records already carry real debugnames as
            # their header (no [obj_N] placeholder to patch), but no obj id —
            # record order isn't id order, so the id-density mapping below
            # doesn't apply. Resolve id via the inverted obj.pack instead
            # (icons.map_records_by_debugname).
            records = configtext.parse_config_text(
                (all_dir / "all.obj").read_text(errors="replace")
            )
            icons_set, matched, total_records = icons.map_records_by_debugname(
                records, names, icons_out, icons_dir,
                spot_checks=ICON_SPOT_CHECKS_BY_NAME.get(rev),
            )
            print(
                f"rev-{rev}: icons matched {matched}/{total_records} "
                f"content-tree records ({matched / total_records:.1%})",
                file=sys.stderr,
            )
        else:
            # Real debugnames: goscape-cli unpack config (above) only ever
            # synthesizes `[obj_N]` placeholder headers (binary configs carry
            # no debug name). The content tree's git-tracked pack/obj.pack is
            # the id=debugname source of truth (see icons.load_obj_pack), so
            # patch those names into all.obj before parsing.
            icons.patch_debugnames(all_dir / "all.obj", names)
            records = configtext.parse_config_text(
                (all_dir / "all.obj").read_text(errors="replace")
            )
            icons_set = icons.map_records(
                records, total, icons_out, icons_dir,
                spot_checks=ICON_SPOT_CHECKS.get(rev),
            )
        # "Files copied" — may be < icondump's own rendered count for
        # content-tree revisions (unmatched records get no icon); equal to it
        # for cache-backed revisions (density check above already enforces 1:1
        # record<->id coverage).
        counts["icons"] = len(icons_set)

    counts |= families.generate_config_families(all_dir, overlay, icons_set)
    if counts["items"] < FLOOR_ITEMS:
        raise SystemExit(
            f"rev-{rev}: only {counts['items']} items — floor is {FLOOR_ITEMS}"
        )


def generate_commands(rev: str, branch: str, overlay: Path, content: Path,
                      counts: dict[str, int]) -> None:
    go_src = snapshots.git_show(
        paths.GOSCAPE_REPO, branch, "modules/world/handlers_game.go")
    if go_src is None:
        raise SystemExit(f"{branch}: modules/world/handlers_game.go missing")
    cheats = commands.parse_go_cheat_gates(go_src)
    # The engine commands have a floor of their own: the script commands alone
    # clear FLOOR_COMMANDS, so a parser that had stopped matching the server's
    # dispatch switch would otherwise publish a page with no engine command on
    # it.
    if len(cheats) < FLOOR_ENGINE_COMMANDS:
        raise SystemExit(
            f"rev-{rev}: only {len(cheats)} engine commands found in "
            f"handlers_game.go — floor is {FLOOR_ENGINE_COMMANDS}"
        )
    counts["commands"] = commands.render_commands_page(
        cheats, commands.scan_debugprocs(content),
        overlay / "player" / "commands.md",
        commands.parse_debugproc_gate(go_src),
    )
    if counts["commands"] < FLOOR_COMMANDS:
        raise SystemExit(
            f"rev-{rev}: only {counts['commands']} commands — floor is {FLOOR_COMMANDS}"
        )


def comparison_lines(summary: dict, notes: dict[str, str]) -> list[str]:
    lines = [
        GENERATED,
        "", "# Revision comparison", "",
        "| Revision | Items | Icons | NPCs | Locations | Varps | Commands | Music | Places |",
        "|---|---|---|---|---|---|---|---|---|",
    ]
    for rev, c in summary.items():
        lines.append(
            f"| rev-{rev} | {c.get('items', '')} | {c.get('icons', '')} "
            f"| {c.get('npcs', '')} | {c.get('locs', '')} | {c.get('varps', '')} "
            f"| {c.get('commands', '')} | {c.get('music', '')} "
            f"| {c.get('places', '')} |"
        )
    noted = [rev for rev in summary if notes.get(rev)]
    if noted:
        lines.append("")
        for rev in noted:
            lines.append(f"- **rev-{rev}:** {notes[rev]}")
    return lines


def write_comparison(summary: dict, notes: dict[str, str], docs_dir: Path) -> None:
    (docs_dir / "player" / "revision-comparison.md").write_text(
        "\n".join(comparison_lines(summary, notes)) + "\n"
    )


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--revision", default="all")
    ap.add_argument("--steps", default=",".join(ALL_STEPS))
    args = ap.parse_args()
    data = load()
    steps = set(args.steps.split(","))
    if unknown := steps - set(ALL_STEPS):
        ap.error(f"unknown steps: {', '.join(sorted(unknown))}")
    revs = data["order"] if args.revision == "all" else [args.revision]
    summary = {}
    for rev in revs:
        summary[rev] = run_revision(rev, data["revisions"][rev], steps)
        print(f"rev-{rev}: {summary[rev]}")
    print("summary:", summary)
    if args.revision == "all" and steps == set(ALL_STEPS):
        notes = {
            rev: rcfg["note"]
            for rev, rcfg in data["revisions"].items() if "note" in rcfg
        }
        write_comparison(summary, notes, ROOT / "docs")


if __name__ == "__main__":
    main()
