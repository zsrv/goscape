"""Run a rev branch's `goscape-cli unpack config` against a packed cache."""
import subprocess
from pathlib import Path


def run_unpack(cli: Path, cache: Path, revision: int, workdir: Path) -> Path:
    src = workdir / "src"
    src.mkdir(parents=True, exist_ok=True)
    subprocess.run(
        [str(cli), "unpack", "config",
         "-cache-dir", str(cache),
         "-src-dir", str(src),
         "-revision", str(revision)],
        check=True,
    )
    out = src / "scripts" / "_unpack" / str(revision)
    if not (out / "all.obj").exists():
        raise SystemExit(f"unpack produced no all.obj under {out}")
    return out
