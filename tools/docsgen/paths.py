"""Where docsgen finds the three repositories it reads.

docsgen builds per-revision pages out of repositories it does not own: goscape
itself (its rev branches), goscape-client (whose `cmd/icondump` draws the item
icons) and Lost City's Content. It reads them with git, at a branch or a commit,
and never looks at the files that happen to be checked out in them.

The default assumes the conventional layout, ``<root>/zsrv/goscape``,
``<root>/zsrv/goscape-client`` and ``<root>/LostCityRS/Content``, with this
checkout two levels below ``<root>``. ``GOSCAPE_SRC_ROOT`` names another root, and
``GOSCAPE_REPO``, ``GOSCAPE_CLIENT_REPO`` and ``GOSCAPE_CONTENT_REPO`` a single
repository wherever it is, bare ones included.
"""
import os
from pathlib import Path

# tools/docsgen/paths.py -> tools/docsgen -> tools -> <repo root>
REPO_ROOT = Path(__file__).resolve().parent.parent.parent

SRC_ROOT = Path(os.environ.get("GOSCAPE_SRC_ROOT") or REPO_ROOT.parent.parent)

GOSCAPE_REPO = Path(
    os.environ.get("GOSCAPE_REPO") or SRC_ROOT / "zsrv" / "goscape")
CLIENT_REPO = Path(
    os.environ.get("GOSCAPE_CLIENT_REPO") or SRC_ROOT / "zsrv" / "goscape-client")
CONTENT_REPO = Path(
    os.environ.get("GOSCAPE_CONTENT_REPO") or SRC_ROOT / "LostCityRS" / "Content")
