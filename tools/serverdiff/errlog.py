#!/usr/bin/env python3
"""errlog.py <scenario> — the script errors in the two servers' logs of a run.

Engine-TS prints a script error to the console as the lines "script error: ...",
"file: ...", "", "stack backtrace:", "    1: ..." (ScriptRunner.ts:215-226
@e1dea19f); goscape writes one log record with the same message, file and
backtrace as attributes. Compares the two lists, in order; exit 1 if they
differ. Reads $SERVERDIFF_WORK/out/<scenario>.{ts,go}.log.
"""
import os
import re
import sys

out = os.path.join(os.environ.get("SERVERDIFF_WORK", os.path.join(os.path.dirname(os.path.abspath(__file__)), "work")), "out")


def ts_errors(path):
    errors, lines = [], open(path, encoding="utf-8", errors="replace").read().split("\n")
    i = 0
    while i < len(lines):
        if not lines[i].startswith("script error: "):
            i += 1
            continue
        e = [lines[i], lines[i + 1]]
        i += 4  # the error, the file, an empty line, "stack backtrace:"
        while i < len(lines) and re.match(r"    \d+: ", lines[i]):
            e.append(lines[i].strip())
            i += 1
        errors.append(e)
    return errors


def unquote(v):
    return re.sub(r"\\(.)", r"\1", v[1:-1]) if v.startswith('"') else v


def go_errors(path):
    errors = []
    for line in open(path, encoding="utf-8", errors="replace"):
        if "script execute error" not in line:
            continue
        a = dict(re.findall(r'(\w+)=("(?:[^"\\]|\\.)*"|\S*)', line))
        frames = unquote(a["backtrace"])[len("[stack backtrace:"):-1]
        errors.append(["script error: " + unquote(a["err"]), "file: " + unquote(a["file"])] + [f.strip() for f in re.split(r" +(?=\d+: \[)", frames) if f.strip()])
    return errors


ts, go = (f(os.path.join(out, f"{sys.argv[1]}.{side}.log")) for f, side in ((ts_errors, "ts"), (go_errors, "go")))
bad = 0
for i in range(max(len(ts), len(go))):
    t, g = (x[i] if i < len(x) else None for x in (ts, go))
    if t != g:
        bad += 1
        if bad <= 10:
            print(f"error {i + 1}:\n  ts {t}\n  go {g}")
print(f"script errors logged: {len(ts)} by Engine-TS, {len(go)} by goscape; {bad} differ")
sys.exit(1 if bad else 0)
