"""The workflows on this branch name third-party actions by commit hash.

A tag such as ``@v7`` is a name its owner can point at other code at any
time, and that code runs with this repository's token. A full commit hash
cannot be moved. The revision branches hold their own workflows to the same
rule with a Go test (cmd/goscape/app/workflows_guard_test.go).
"""

import re
from pathlib import Path

WORKFLOWS = Path(__file__).resolve().parents[3] / ".github" / "workflows"
USES = re.compile(r"^\s*-?\s*uses:\s*(\S+)")
PINNED = re.compile(r"^[^@\s]+@[0-9a-f]{40}$")


def test_actions_are_pinned_by_commit():
    files = sorted(WORKFLOWS.glob("*.y*ml"))
    assert files, f"no workflow files under {WORKFLOWS}; the scan is broken"

    seen, unpinned = 0, []
    for path in files:
        for number, line in enumerate(path.read_text().splitlines(), start=1):
            match = USES.match(line)
            if not match:
                continue
            seen += 1
            ref = match.group(1).strip("\"'")
            if ref.startswith("./"):
                continue  # this repository's own workflow or action
            if not PINNED.match(ref):
                unpinned.append(f"{path.name}:{number}: {ref}")

    assert seen, "found no `uses:` line in any workflow; the scan is broken"
    assert not unpinned, "not pinned by a full commit hash: " + ", ".join(unpinned)


def test_the_daily_scan_covers_every_revision_the_site_is_built_for():
    """The scan's branch list and the docs build's revision list agree."""
    scan = (WORKFLOWS / "vulnerabilities.yml").read_text()
    branches = re.search(r"branch:\s*\[([^\]]*)\]", scan)
    assert branches, "vulnerabilities.yml has no branch matrix"
    scanned = sorted(b.strip() for b in branches.group(1).split(","))

    docs = (WORKFLOWS / "docs.yml").read_text()
    revisions = re.search(r"for rev in ([0-9. ]+);", docs)
    assert revisions, "docs.yml has no revision loop"
    built = sorted(f"rev-{r}" for r in revisions.group(1).split())

    assert scanned == built
