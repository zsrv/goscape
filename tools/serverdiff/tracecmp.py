#!/usr/bin/env python3
"""tracecmp.py trace-ts.txt trace-go.txt [ts-transcript] — first random draw
whose call-site class differs between the two servers."""
import re, sys
def norm(x):
    if 'wanderMode' in x: return 'W'            # Npc.wanderMode 1/8 roll
    if 'wander' in x: return 'w'                # Npc.wander dx/dz
    if 'NumberOps' in x or 'randTrunc' in x: return 'S'   # RANDOM / RANDOMINC
    if 'World.ts:2151' in x or 'World.ts:2152' in x or 'handleLogin' in x or 'World.onClientData' in x: return 'L'  # login seed
    if 'ServerOps.ts:334' in x or 'handleMapFindSquare' in x: return 'M'
    if 'PathingEntity.randomWalk' in x or 'randomWalk' in x: return 'R'
    if 'Npc.ts:284' in x or 'huntAll' in x or 'npc_hunt' in x or 'consumeHunt' in x or 'huntTick' in x: return 'H'
    if 'PlayerOps' in x or 'handleStatRandom' in x: return 'T'
    if 'World.ts:611' in x or 'afk' in x.lower() or 'processClientsIn' in x: return 'A'
    if 'NaivePathFinder' in x or 'cardinalDestination' in x: return 'N'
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
