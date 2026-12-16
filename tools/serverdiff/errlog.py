#!/usr/bin/env python3
"""errlog.py <ts log> <go log> — the script errors the two servers logged.

Engine-TS prints each with console.error (ScriptRunner.ts:186-226 @3c16994c):

    <time>  ERROR  Player script error - pid:P name:N      (or "NPC script error - ...", or nothing)
    script error: <message>
    file: <file>
                                                           (an empty line)
    stack backtrace:
        1: <script> - <file>:<line>
        ...

goscape writes one record with the same texts (Server.logScriptError): the
first line is its msg, the others its err, file and backtrace attributes. Both
are brought to the same form and compared in order, word for word.
"""
import re
import sys


def ts(path):
    out, cur, head = [], None, ''
    for line in open(path, encoding='utf-8', errors='replace'):
        line = re.sub(r'\x1b\[[0-9;]*m', '', line.rstrip('\n'))
        m = re.search(r'\tERROR\t?\s*((?:Player|NPC) script error - .*)$', line) or re.search(r' ERROR\s+((?:Player|NPC) script error - .*)$', line)
        if m:
            head, cur = m.group(1), None
        elif line.startswith('script error: '):
            cur = [head or 'script error', line[len('script error: '):], None, []]
            out.append(cur)
            head = ''
        elif cur is not None and cur[2] is None and line.startswith('file: '):
            cur[2] = line[len('file: '):]
        elif cur is not None and (line == 'stack backtrace:' or re.match(r'    \d+: ', line)):
            cur[3].append(line)
        elif line != '':
            cur = None
    return [(h, e, f, '[' + ' '.join(b) + ']') for h, e, f, b in out]


def go(path):
    field = re.compile(r'(\w+)=("(?:[^"\\]|\\.)*"|\S*)')
    out = []
    for line in open(path, encoding='utf-8', errors='replace'):
        kv = {k: v for k, v in field.findall(line)}
        unq = lambda v: re.sub(r'\\(.)', r'\1', v[1:-1]) if v.startswith('"') else v
        kv = {k: unq(v) for k, v in kv.items()}
        if 'backtrace' in kv and 'script error' in kv.get('msg', ''):
            out.append((kv['msg'], kv['err'], kv['file'], kv['backtrace']))
    return out


a, b = ts(sys.argv[1]), go(sys.argv[2])
if a == b:
    print(f'script errors logged: identical ({len(a)})')
    sys.exit(0)
print(f'script errors logged: DIFFERENT (ts {len(a)}, go {len(b)})')
for i in range(max(len(a), len(b))):
    x, y = a[i] if i < len(a) else None, b[i] if i < len(b) else None
    if x != y:
        print(f'  #{i + 1}\n    ts {x}\n    go {y}')
        break
sys.exit(1)
