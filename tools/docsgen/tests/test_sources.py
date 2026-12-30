import subprocess

import pytest

from tools.docsgen import sources
from tools.docsgen.__main__ import ICON_SPOT_CHECKS, ICON_SPOT_CHECKS_BY_NAME, load

A, B, C = "a" * 40, "b" * 40, "c" * 40

TWO_SECTIONS = f"""\
## rev-1 — Go branch `rev-1`

| Repo | Role | URL | Branch | Pinned commit |
|---|---|---|---|---|
| Engine-TS | the source | https://example.org/Engine-TS | `1` | `{C}` |
| Content | game content | https://example.org/Content | `1` | `{A}` |

Moved from `{C}`.

## rev-1.2 — Go branch `rev-1.2`

| Content | game content | https://example.org/Content | `1.2` | `{B}` |

## Future revisions
"""


def test_content_pin_is_the_one_of_the_revisions_own_section():
    assert sources.content_pin(TWO_SECTIONS, "1") == A
    assert sources.content_pin(TWO_SECTIONS, "1.2") == B


@pytest.mark.parametrize("text, rev", [
    (TWO_SECTIONS, "3"),
    ("## rev-3 — Go branch `rev-3`\n\nno table yet\n", "3"),
    (TWO_SECTIONS.replace("## rev-1.2 — Go branch `rev-1.2`", ""), "1"),
])
def test_no_pin_or_two_pins_is_an_error(text, rev):
    with pytest.raises(SystemExit):
        sources.content_pin(text, rev)


def test_every_revision_of_the_site_has_a_content_pin():
    data = load()
    assert set(data["order"]) == set(data["revisions"])
    assert data["latest"] == data["order"][-1]
    references = sources.REFERENCES.read_text()
    pins = {rev: sources.content_pin(references, rev) for rev in data["order"]}
    assert len(set(pins.values())) == len(pins)
    assert set(ICON_SPOT_CHECKS) | set(ICON_SPOT_CHECKS_BY_NAME) == set(data["order"])


def git(repo, *args):
    return subprocess.run(
        ["git", "-C", str(repo), "-c", "user.name=t", "-c", "user.email=t@example.org",
         "-c", "commit.gpgsign=false", *args],
        check=True, capture_output=True, text=True,
    ).stdout.strip()


def test_export_takes_the_commit_and_not_what_is_checked_out(tmp_path):
    repo = tmp_path / "repo"
    repo.mkdir()
    git(repo, "init", "-q")
    (repo / "obj.pack").write_text("0=old\n")
    git(repo, "add", "obj.pack")
    git(repo, "commit", "-q", "-m", "one")
    pinned = git(repo, "rev-parse", "HEAD")
    (repo / "obj.pack").write_text("0=new\n")
    git(repo, "commit", "-q", "-a", "-m", "two")
    (repo / "obj.pack").write_text("0=not committed\n")

    out = sources.export(repo, pinned, tmp_path / "out")

    assert (out / "obj.pack").read_text() == "0=old\n"
    assert not (out / ".git").exists()
    assert (repo / "obj.pack").read_text() == "0=not committed\n"


def test_export_of_a_commit_the_repository_does_not_have(tmp_path):
    repo = tmp_path / "repo"
    repo.mkdir()
    git(repo, "init", "-q")
    with pytest.raises(SystemExit, match="fetch it"):
        sources.export(repo, A, tmp_path / "out")
