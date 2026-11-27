#!/usr/bin/env python3
"""tracecmp.py trace-ts.txt trace-go.txt [ts-transcript] — first random draw
whose call-site class differs between the two servers."""
import re, sys
def norm(x):
    # REVISION-SPECIFIC: the call sites of this pin (e1dea19f) and their Go
    # counterparts. At this pin Npc.randomWalk IS the wander offset roll.
    if 'wanderMode' in x: return 'W'            # Npc.wanderMode 1/8 roll (Npc.ts:701)
    if 'Npc.ts:683' in x or 'Npc.ts:684' in x or 'wanderOffset' in x: return 'w'   # Npc.randomWalk dx/dz
    if 'NumberOps' in x or 'randTrunc' in x: return 'S'   # RANDOM / RANDOMINC
    if 'TcpServer.ts' in x or 'handleTCPConn' in x: return 'L'  # connection seed
    if 'ServerOps.ts' in x or 'handleMapFindSquare' in x: return 'M'
    if 'Npc.ts:275' in x or 'huntAll' in x or 'npc_hunt' in x or 'consumeHunt' in x or 'huntTick' in x: return 'H'
    if 'PlayerOps' in x or 'handleStatRandom' in x: return 'T'
    if 'World.ts:608' in x or 'afk' in x.lower() or 'processClientsIn' in x: return 'A'
    if 'InputTracking' in x or 'world.offset' in x: return 'I'   # tracking schedule jitter
    if 'ClientCheatHandler' in x or 'handleClientCheat' in x: return 'C'   # ::givecrap
    if 'World.ts:1638' in x or 'pmid' in x.lower(): return 'P'   # private-message id
    return x
def load(p):
    out=[]
    for l in open(p):
        if 'JavaRandom' in l and 'new JavaRandom' in l: continue
        out.append(norm(l.split(' ',1)[1].strip()))
    return out
ts=load(sys.argv[1]); go=load(sys.argv[2])
print('draws traced', len(ts), len(go))
n=min(len(ts),len(go))
for i in range(n):
    if ts[i]!=go[i]:
        print('first difference at draw', i)
        print(' ts', ''.join(c if len(c)==1 else '['+c+']' for c in ts[max(0,i-30):i+30]))
        print(' go', ''.join(c if len(c)==1 else '['+c+']' for c in go[max(0,i-30):i+30]))
        break
else:
    print('no difference in the first', n)
