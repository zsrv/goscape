#!/usr/bin/env python3
"""Inputs for the differential fuzz of goscape's pkg/script against the reference:

    python3 scriptdecode_inputs.py <decode inputs> <parse inputs>

writes the script blobs for ScriptFile.decode and the (script.dat, script.idx)
pairs for ScriptProvider.parse that scriptdecode.ts then runs the reference
on. Deterministic (seeded): it reproduces the inputs of
pkg/script/testdata/{decode,parse}_fuzz.tsv.gz."""
import random, struct, sys

rnd = random.Random(225)

def script(name, src, key=-1, params=b'', lines=(), code=b'', counts=(0, 0, 0, 0), switches=(), ninstr=None, trailer_len=None):
    b = name + b'\0' + src + b'\0' + struct.pack('>i', key) + bytes([len(params)]) + params
    b += struct.pack('>H', len(lines))
    for pc, ln in lines:
        b += struct.pack('>ii', pc, ln)
    b += code
    sw = bytes([len(switches)])
    for t in switches:
        sw += struct.pack('>H', len(t))
        for k, v in t:
            sw += struct.pack('>ii', k, v)
    b += struct.pack('>i', 0 if ninstr is None else ninstr) + struct.pack('>HHHH', *counts) + sw
    b += struct.pack('>H', len(sw) if trailer_len is None else trailer_len)
    return b

def ins(op, operand):
    b = struct.pack('>H', op)
    if op == 3:
        return b + operand + b'\0'
    if op > 100 or op in (21, 30, 31, 22, 6):  # RETURN, POP_INT_DISCARD, POP_STRING_DISCARD, GOSUB, JUMP
        return b + bytes([operand & 0xff])
    return b + struct.pack('>i', operand)

RET = ins(21, 0)
bases = {
    'minimal': script(b'[proc,a]', b'a.rs2', code=RET, ninstr=1),
    'ints': script(b'[proc,ints]', b'dir/ints.rs2', lines=[(0, 1), (2, 2)], code=ins(0, 7) + ins(0, -1) + ins(4000, 0) + RET, ninstr=4, counts=(2, 0, 1, 0)),
    'strings': script(b'[opheld1,bread]', b'food.rs2', key=0x00090420, params=b'\x69\x73', lines=[(0, 3)], code=ins(3, b'You eat the bread.') + ins(4003, 0) + ins(3, b'') + ins(31, 0) + RET, ninstr=5, counts=(0, 1, 1, 1)),
    'switch': script(b'[proc,sw]', b'sw.rs2', lines=[(0, 1), (3, 4), (5, 6)], code=ins(33, 0) + ins(51, 0) + ins(6, 2) + ins(0, 1) + RET + ins(0, 2) + RET, ninstr=7, counts=(1, 0, 1, 0), switches=[[(1, 1), (-5, 3), (2147483647, 3)], []]),
    'dupkeys': script(b'[proc,dup]', b'd.rs2', code=ins(51, 0) + RET, ninstr=2, switches=[[(4, 1), (4, 9), (-1, 2), (4, 3)]]),
    # the compiler's bytes for mes("\U0001F600"): one byte per UTF-16 unit, d83d de00 -> 3d 00, then the terminator
    'astral': script(b'[proc,astral]', b'astral.rs2', lines=[(0, 2)], code=struct.pack('>H', 3) + b'\x3d\x00' + b'\0' + ins(4003, 0) + RET, ninstr=3),
    'astral2': script(b'[proc,astral2]', b'astral.rs2', lines=[(0, 2)], code=ins(0, 5) + struct.pack('>H', 3) + b'a\x3d\x00b' + b'\0' + ins(4003, 0) + ins(0, 9) + RET, ninstr=5),
    'latin1': script(b'[proc,\xe9\xff]', b'\x80.rs2', code=ins(3, b'\xa3\xff\x7f\x01') + RET, ninstr=2),
    'counts': script(b'[proc,c]', b'c.rs2', code=RET, ninstr=1, counts=(65535, 65535, 65535, 65535)),
    'ninstr-short': script(b'[proc,n]', b'n.rs2', code=ins(0, 1) + ins(0, 2) + RET, ninstr=1),
    'ninstr-long': script(b'[proc,n]', b'n.rs2', code=ins(0, 1) + RET, ninstr=9),
    'ninstr-neg': script(b'[proc,n]', b'n.rs2', code=RET, ninstr=-1),
    'ninstr-huge': script(b'[proc,n]', b'n.rs2', code=RET, ninstr=0x7fffffff),
    'nocode': script(b'[proc,e]', b'e.rs2', code=b'', ninstr=0),
    'unterminated-op': script(b'[proc,u]', b'u.rs2', code=struct.pack('>H', 3) + b'abc', ninstr=1),
    'op-across-trailer': script(b'[proc,x]', b'x.rs2', code=RET + struct.pack('>H', 0) + b'\x01', ninstr=2),
    'opcode-only': script(b'[proc,o]', b'o.rs2', code=RET + b'\x00', ninstr=2),
    'trailer-len-0': script(b'[proc,t]', b't.rs2', code=RET, ninstr=1, trailer_len=0),
    'trailer-len-big': script(b'[proc,t]', b't.rs2', code=RET, ninstr=1, trailer_len=60000),
    'trailer-into-header': script(b'[proc,t]', b't.rs2', code=RET, ninstr=1, trailer_len=12),
    'noname': script(b'', b'', code=RET, ninstr=1),
    'many-params': script(b'[proc,p]', b'p.rs2', params=bytes(range(255)), code=RET, ninstr=1),
}

cases = []
def add(b):
    cases.append(bytes(b))

for name, b in bases.items():
    add(b)
# every truncation of a few bases, from the end and from the front
for name in ('minimal', 'strings', 'switch', 'astral'):
    b = bases[name]
    for n in range(len(b)):
        add(b[:n])
    for n in range(1, len(b), 3):
        add(b[n:])
# mutations
def mutate(b):
    b = bytearray(b)
    for _ in range(rnd.choice((1, 1, 1, 2, 3))):
        kind = rnd.randrange(7)
        if not b:
            b.append(rnd.randrange(256)); continue
        i = rnd.randrange(len(b))
        if kind == 0:
            b[i] ^= 1 << rnd.randrange(8)
        elif kind == 1:
            b[i] = rnd.choice((0, 0, 1, 3, 21, 0x7f, 0x80, 0xff, rnd.randrange(256)))
        elif kind == 2:
            b.insert(i, rnd.choice((0, 0xff, rnd.randrange(256))))
        elif kind == 3:
            del b[i]
        elif kind == 4:   # the trailer length word
            b[-2:] = struct.pack('>H', rnd.choice((0, 1, 2, 12, 13, len(b), len(b) - 14, len(b) - 15, rnd.randrange(65536))) & 0xffff)
        elif kind == 5:   # a count somewhere: 2 bytes
            if len(b) >= 2:
                j = rnd.randrange(len(b) - 1)
                b[j:j + 2] = struct.pack('>H', rnd.choice((0, 1, 255, 256, 65535, rnd.randrange(65536))))
        else:
            del b[i:i + rnd.randrange(1, 9)]
    return bytes(b)
keys = list(bases)
for _ in range(1600):
    add(mutate(bases[rnd.choice(keys)]))
# raw bytes
for n in list(range(0, 40)) + [64, 100, 200]:
    add(bytes(n)); add(b'\xff' * n)
for _ in range(300):
    add(bytes(rnd.randrange(256) for _ in range(rnd.choice((15, 16, 17, 18, 20, 24, 32, 48, 64, 96)))))
seen = set(); out = []
for c in cases:
    if c not in seen:
        seen.add(c); out.append(c)
open(sys.argv[1], 'w').write(''.join((c.hex() or '-') + '\n' for c in out))

# ---- loader cases: "<dat hex> <idx hex>"
def pack(scripts, entries=None, version=26, sizes=None, idx_entries=None):
    n = len(scripts) if entries is None else entries
    dat = struct.pack('>ii', n, version) + b''.join(scripts)
    sz = [len(s) for s in scripts] if sizes is None else sizes
    idx = struct.pack('>i', n if idx_entries is None else idx_entries) + b''.join(struct.pack('>i', s) for s in sz)
    return dat, idx
A, B, C = bases['minimal'], bases['strings'], bases['switch']
bad = bases['strings'][:30]
P = []
P.append(pack([A, B, C]))
P.append(pack([]))
P.append(pack([A, b'', C]))                                   # an empty slot
P.append(pack([A, bad, C]))                                   # the middle one is cut short
P.append(pack([bad, A, C]))
P.append(pack([A, C, bad]))
P.append(pack([A, bases['astral'], C]))
P.append(pack([A, bases['ninstr-short'], bases['ninstr-long'], bases['op-across-trailer']]))
P.append(pack([A, A, bases['dupkeys']]))                      # one name twice
P.append(pack([B, B]))                                        # one lookup key twice
P.append(pack([A, B, C], version=25))
P.append(pack([A, B, C], version=0))
P.append(pack([A, B, C], entries=2))                          # fewer entries than there are
P.append(pack([A, B, C], entries=4))                          # more entries than the idx has
P.append(pack([A, B, C], entries=-1))
P.append(pack([A, B, C], entries=0))
P.append(pack([A, B, C], entries=0x7fffffff))
P.append(pack([A, B, C], sizes=[len(A), -1, len(C)]))         # a negative size
P.append(pack([A, B, C], sizes=[len(A), len(B) + len(C) + 50, 0]))   # runs past the end of the dat
P.append(pack([A, B, C], sizes=[len(A), len(B), len(C) + 40]))       # the last one too long: zero padded
P.append(pack([A, B, C], sizes=[len(A), len(B), 1 << 20]))
P.append(pack([A, B, C], sizes=[len(A) - 1, len(B), len(C)]))        # misaligned from the first
P.append(pack([A, B, C], sizes=[len(A), 0, len(C)]))                 # a size of zero over real bytes
P.append(pack([A, B, C], sizes=[len(A), len(B)]))                    # idx one entry short
P.append(pack([A, B, C], sizes=[]))                                  # idx with no sizes
d, i = pack([A, B, C]); P.append((d, i[:-2]))                        # idx cut inside a size
P.append((d, i[:4])); P.append((d, i[:3])); P.append((d, b''))
P.append((b'', i)); P.append((b'', b'')); P.append((d[:3], i)); P.append((d[:4], i)); P.append((d[:7], i)); P.append((d[:8], i))
P.append((d[:len(d) - 5], i)); P.append((d[:8 + len(A) + 3], i)); P.append((d + b'tail', i + b'tail'))
P.append((d, struct.pack('>i', 99) + i[4:]))                         # the idx's own count is ignored
for _ in range(40):
    ss = [mutate(bases[rnd.choice(keys)]) if rnd.random() < 0.4 else bases[rnd.choice(keys)] for _ in range(rnd.randrange(1, 5))]
    d, i = pack(ss)
    if rnd.random() < 0.3:
        d = d[:rnd.randrange(len(d) + 1)]
    if rnd.random() < 0.3:
        i = i[:rnd.randrange(len(i) + 1)]
    P.append((d, i))
open(sys.argv[2], 'w').write(''.join((d.hex() or '-') + ' ' + (i.hex() or '-') + '\n' for d, i in P))
print(len(out), 'decode cases;', len(P), 'parse cases')
