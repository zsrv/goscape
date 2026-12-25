#!/usr/bin/env python3
"""errlog.py <scenario>.ts.log <scenario>.go.log -- compare what the two
servers LOGGED for script errors. Engine-TS prints a report with printError
("<time>  ERROR  Player <name> script error: ..." and the backtrace); goscape
logs one record whose "report" attribute is the same lines. Exit 0 when the
two lists are equal."""
import json
import re
import sys

HEAD = re.compile(r'ERROR\t\s((?:Player \S+ |NPC .* \(nid \d+\) )?script error: .*)')
LINE = re.compile(r'    \d+: ')


def reports_ts(path):
    out, cur = [], None
    for line in open(path, encoding='utf-8', errors='replace'):
        line = re.sub(r'\x1b\[[0-9;]*m', '', line.rstrip('\n'))
        m = HEAD.search(line)
        if m:
            cur = [m.group(1)]
            out.append(cur)
        elif cur is not None and LINE.match(line):
            cur.append(line)
        else:
            cur = None
    return ['\n'.join(r) for r in out]


def reports_go(path):
    out = []
    for line in open(path, encoding='utf-8', errors='replace'):
        m = re.search(r' report=("(?:[^"\\]|\\.)*")', line)
        if m:
            out.append(json.loads(m.group(1)))
    return out


ts, go = reports_ts(sys.argv[1]), reports_go(sys.argv[2])
for i in range(max(len(ts), len(go))):
    a, b = (r[i] if i < len(r) else '(none)' for r in (ts, go))
    if a != b:
        print(f'script error {i + 1}:\n  Engine-TS {a!r}\n  goscape   {b!r}')
print(f'logged script errors: Engine-TS {len(ts)}, goscape {len(go)}, ' + ('identical' if ts == go else 'DIFFERENT'))
sys.exit(ts != go)
