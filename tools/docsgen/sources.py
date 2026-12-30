"""The files a revision's pages are made of, taken from git at the pinned commit.

The pages describe what a revision branch serves, and that is the Content commit
its section of REFERENCES.md names. docsgen therefore exports that very commit and
packs it with the branch's own goscape-cli: nobody has to keep a checkout or a
packed cache of the right version, and a page cannot be made from an old one.
"""
import os
import re
import subprocess
from pathlib import Path

from . import paths

REFERENCES = paths.REPO_ROOT / "REFERENCES.md"

_SECTION = re.compile(r"^## rev-(\S+) ", re.MULTILINE)
_CONTENT_ROW = re.compile(r"^\| Content \|.*\| `([0-9a-f]{40})` \|\s*$", re.MULTILINE)


def content_pin(references: str, rev: str) -> str:
    """The Content commit in the pin table of `## rev-<rev>` in REFERENCES.md."""
    sections = list(_SECTION.finditer(references))
    for i, m in enumerate(sections):
        if m.group(1) != rev:
            continue
        end = sections[i + 1].start() if i + 1 < len(sections) else len(references)
        pins = _CONTENT_ROW.findall(references, m.end(), end)
        if len(pins) != 1:
            raise SystemExit(
                f"REFERENCES.md: {len(pins)} Content pins in the section of "
                f"rev-{rev}, expected one"
            )
        return pins[0]
    raise SystemExit(f"REFERENCES.md has no section for rev-{rev}")


def export(repo: Path, ref: str, dest: Path) -> Path:
    """Write the files of `ref` in `repo` to `dest`. The repository itself, its
    checkout and its worktrees stay as they are."""
    known = subprocess.run(
        ["git", "-C", str(repo), "rev-parse", "--verify", "--quiet", f"{ref}^{{commit}}"],
        capture_output=True, text=True, check=False,
    )
    if known.returncode != 0:
        raise SystemExit(
            f"{repo} has no {ref}: fetch it, or name another repository "
            "(see tools/docsgen/paths.py)"
        )
    dest.mkdir(parents=True)
    with subprocess.Popen(
        ["git", "-C", str(repo), "archive", "--format=tar", known.stdout.strip()],
        stdout=subprocess.PIPE,
    ) as archive:
        subprocess.run(["tar", "-x", "-C", str(dest)], stdin=archive.stdout, check=True)
    if archive.returncode != 0:
        raise SystemExit(f"git archive of {ref} in {repo} failed")
    return dest


def go_build(src: Path, package: str, out: Path) -> Path:
    """Build one command of an exported tree."""
    subprocess.run(
        ["go", "build", "-trimpath", "-o", str(out), package],
        cwd=src, check=True,
        env=os.environ | {"CGO_ENABLED": "0"},
    )
    return out


def pack(cli: Path, content: Path, raw: Path, out: Path) -> Path:
    """Pack the game cache from a content tree."""
    result = subprocess.run(
        [str(cli), "pack", "--src-dir", str(content), "--raw-dir", str(raw),
         "--out-dir", str(out)],
        stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, check=False,
    )
    if result.returncode != 0:
        raise SystemExit(f"goscape-cli pack failed:\n{result.stdout[-4000:]}")
    return out
