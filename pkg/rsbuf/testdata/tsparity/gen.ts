// Generates the expected values for pkg/rsbuf's parity test by running the
// rsbuf build Engine-TS uses at this branch's pin over scripted scenarios.
//
// At the 244 pin (Engine-TS 9aadcec4) rsbuf is not in the TS tree: it is the
// @2004scape/rsbuf crate, compiled to wasm and pulled in as a dependency
// (package.json: "@2004scape/rsbuf": "^244.1.0"). The generator therefore
// drives that package's exported functions:
//
//   bun run gen.ts <dir of @2004scape/rsbuf@244.1.0> <pin> > expected.json
//
// (the directory that holds package.json and dist/rsbuf.js, e.g.
// <Engine-TS checkout>/node_modules/@2004scape/rsbuf).
//
// Each scenario is a small simulated world driven by a seeded PRNG. The Go
// test (tsparity_test.go) replays exactly the same script against pkg/rsbuf
// and compares, tick by tick, the bytes of every PLAYER_INFO and NPC_INFO
// packet and what every observer tracks with the digests written here. The
// two drivers must stay in step: every rng draw below has a twin, in the
// same order, in tsparity_test.go.
//
// The wasm module keeps its player and npc tables private, so the build-area
// probe is limited to what the exports reveal: hasPlayer / hasNpc for every
// id (a set, in id order) and getNpcObservers. The order entities were
// tracked in, the view distance and the resize counter are not readable
// here; they are covered through the packet bytes, which depend on all
// three.

import { createHash } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { join as pathJoin } from 'node:path';

const [srcDir, pin] = process.argv.slice(2);
if (!srcDir || !pin) {
    console.error('usage: bun run gen.ts <dir of @2004scape/rsbuf> <pin>');
    process.exit(2);
}

const dumpDir = process.env.RSBUF_PARITY_DUMP ?? '';

// xorshift32. Twin: type rng in tsparity_test.go.
class Rng {
    private x: number;
    constructor(seed: number) {
        this.x = seed >>> 0 || 1;
    }
    next(): number {
        let x = this.x;
        x ^= x << 13;
        x >>>= 0;
        x ^= x >>> 17;
        x ^= x << 5;
        x >>>= 0;
        this.x = x;
        return x;
    }
    n(k: number): number {
        return this.next() % k;
    }
}

// Per-mille chances per tick unless noted.
interface Phase {
    until: number; // phase applies while tick < until
    leave: number;
    join: number;
    tele: number;
    far: number;
    walk: number;
    level: number;
    inactive: number;
    hard: number;
    reconnect: number;
    npcLeave: number;
    npcJoin: number;
    npcTele: number;
    npcWalk: number;
    npcInactive: number;
}

interface Scenario {
    name: string;
    seed: number;
    ticks: number;
    maxPlayers: number; // slots 1..maxPlayers
    players: number; // joined at start
    maxNpcs: number; // nids 0..maxNpcs-1
    npcs: number; // spawned at start
    spread: number; // tiles either side of the centre
    levels: number; // 1 = everything on level 0
    observers: number; // slots 1..observers get info packets
    mask: number; // per-mille chance of each info mask per entity per tick
    appLen: number; // appearance block length is 1..appLen
    posMax: number; // PLAYER_INFO pos argument is 0..posMax
    phases: Phase[];
}

const quiet: Omit<Phase, 'until'> = {
    leave: 0, join: 0, tele: 0, far: 0, walk: 0, level: 0, inactive: 0, hard: 0, reconnect: 0,
    npcLeave: 0, npcJoin: 0, npcTele: 0, npcWalk: 0, npcInactive: 0
};

const base: Scenario = {
    name: '', seed: 1, ticks: 20, maxPlayers: 8, players: 4, maxNpcs: 8, npcs: 4,
    spread: 10, levels: 1, observers: 8, mask: 0, appLen: 1, posMax: 0, phases: [{ ...quiet, until: 1 << 30 }]
};

const scenarios: Scenario[] = [
    {
        // A handful of entities wandering in and out of view.
        ...base, name: 'wander', seed: 0x1234567, ticks: 60, maxPlayers: 24, players: 16, maxNpcs: 40, npcs: 30,
        spread: 22, observers: 24,
        phases: [{ ...quiet, until: 1 << 30, leave: 20, join: 60, tele: 30, walk: 500, inactive: 20, hard: 15, npcLeave: 15, npcJoin: 40, npcTele: 30, npcWalk: 300, npcInactive: 20 }]
    },
    {
        // Level changes and jumps past the view distance: the rebuild path.
        ...base, name: 'rebuild', seed: 0x2468ace, ticks: 60, maxPlayers: 40, players: 36, maxNpcs: 60, npcs: 60,
        spread: 12, levels: 3, observers: 40,
        phases: [{ ...quiet, until: 1 << 30, leave: 10, join: 100, tele: 60, far: 40, walk: 300, level: 40, reconnect: 20, npcTele: 20, npcWalk: 200 }]
    },
    {
        // More players than an observer may track, all within a few tiles:
        // the view distance shrinks and the nearest-first search takes over.
        // Then most of them leave and it grows back.
        ...base, name: 'crowd', seed: 0x9e3779b, ticks: 80, maxPlayers: 420, players: 420, maxNpcs: 0, npcs: 0,
        spread: 5, observers: 40,
        phases: [
            { ...quiet, until: 30, walk: 250, tele: 5 },
            { ...quiet, until: 37, walk: 250, leave: 250 },
            { ...quiet, until: 1 << 30, walk: 250, join: 2 }
        ]
    },
    {
        // A crowd that is exactly large enough to sit at the tracking cap,
        // spread so that shrinking the view drops players at the edge.
        ...base, name: 'crowd-edge', seed: 0x51ed270, ticks: 50, maxPlayers: 340, players: 330, maxNpcs: 0, npcs: 0,
        spread: 12, observers: 10,
        phases: [
            { ...quiet, until: 20, walk: 400, tele: 20 },
            { ...quiet, until: 1 << 30, walk: 400, leave: 30, join: 30, far: 10 }
        ]
    },
    {
        // More npcs than an observer may track.
        ...base, name: 'npc-crowd', seed: 0x7f4a7c1, ticks: 40, maxPlayers: 6, players: 6, maxNpcs: 400, npcs: 360,
        spread: 9, observers: 6,
        phases: [{ ...quiet, until: 1 << 30, walk: 300, tele: 20, npcLeave: 20, npcJoin: 60, npcTele: 20, npcWalk: 300, npcInactive: 30 }]
    },
    {
        // Everything at once, with info masks: appearances, chat, damage,
        // forced movement, facing. Small enough to read in a dump.
        ...base, name: 'masks', seed: 0x3c6ef37, ticks: 80, maxPlayers: 20, players: 14, maxNpcs: 30, npcs: 24,
        spread: 16, levels: 2, observers: 20, mask: 120, appLen: 40, posMax: 30,
        phases: [{ ...quiet, until: 1 << 30, leave: 25, join: 80, tele: 40, far: 10, walk: 450, level: 15, inactive: 15, hard: 10, reconnect: 15, npcLeave: 20, npcJoin: 60, npcTele: 30, npcWalk: 350, npcInactive: 20 }]
    },
    {
        // Entities that keep facing something while observers come and go:
        // what a newly visible entity's block carries.
        ...base, name: 'facing', seed: 0x5bd1e99, ticks: 80, maxPlayers: 30, players: 24, maxNpcs: 40, npcs: 36,
        spread: 13, observers: 30, mask: 60, appLen: 12, posMax: 0,
        phases: [{ ...quiet, until: 1 << 30, tele: 120, walk: 300, npcTele: 120, npcWalk: 200 }]
    },
    {
        // Large appearance blocks and a crowd arriving together, so the
        // packet budget decides who is introduced each tick; the output
        // buffer position varies widely.
        ...base, name: 'budget', seed: 0x165667b, ticks: 40, maxPlayers: 240, players: 230, maxNpcs: 0, npcs: 0,
        spread: 9, observers: 16, mask: 150, appLen: 200, posMax: 1500,
        phases: [
            { ...quiet, until: 12, walk: 300 },
            { ...quiet, until: 1 << 30, walk: 300, tele: 60, leave: 40, join: 200, reconnect: 40 }
        ]
    },
    {
        // The same squeeze for npcs: many of them talking at once, behind a
        // PLAYER_INFO packet that has already used part of the buffer.
        ...base, name: 'npc-budget', seed: 0x27d4eb2, ticks: 40, maxPlayers: 60, players: 60, maxNpcs: 300, npcs: 250,
        spread: 8, observers: 10, mask: 700, appLen: 250, posMax: 800,
        phases: [{ ...quiet, until: 1 << 30, walk: 200, tele: 30, reconnect: 30, npcTele: 60, npcWalk: 300, npcLeave: 30, npcJoin: 100 }]
    },
    {
        // A player crowd over the tracking cap with masks on: shrinking
        // view, nearest-first fill and the budget together.
        ...base, name: 'crowd-masks', seed: 0x85ebca6, ticks: 45, maxPlayers: 400, players: 380, maxNpcs: 20, npcs: 20,
        spread: 6, observers: 8, mask: 80, appLen: 60, posMax: 200,
        phases: [
            { ...quiet, until: 25, walk: 300, tele: 10 },
            { ...quiet, until: 1 << 30, walk: 300, leave: 150, join: 20 }
        ]
    }
];

const CX = 3200;
const CZ = 3200;
const DX = [-1, 0, 1, -1, 1, -1, 0, 1];
const DZ = [-1, -1, -1, 0, 0, 1, 1, 1];

interface P {
    live: boolean;
    x: number; z: number; level: number;
    lastX: number; lastZ: number; lastLevel: number;
    originX: number; originZ: number;
    appearance: Uint8Array; lastAppearance: number; needAppearance: boolean;
    faceEntity: number; orientX: number; orientZ: number;
}

interface N {
    live: boolean;
    x: number; z: number; level: number; ntype: number;
    faceEntity: number; orientX: number; orientZ: number;
}

function sha(parts: Uint8Array[]): string {
    const h = createHash('sha256');
    for (const part of parts) {
        const len = Buffer.alloc(4);
        len.writeUInt32BE(part.length);
        h.update(len);
        h.update(part);
    }
    return h.digest('hex');
}

function randBytes(rng: Rng, n: number): Uint8Array {
    const out = new Uint8Array(n);
    for (let i = 0; i < n; i++) {
        out[i] = rng.n(256);
    }
    return out;
}

function randText(rng: Rng, n: number): string {
    let s = '';
    for (let i = 0; i < n; i++) {
        s += String.fromCharCode(32 + rng.n(95));
    }
    return s;
}

// A fresh wasm instance per call: the module's tables are globals of the
// instance, and wasm-pack's nodejs target instantiates on require.
const req = createRequire(import.meta.url);
function load(): any {
    const entry = req.resolve(pathJoin(srcDir, 'dist', 'rsbuf.js'));
    delete req.cache[entry];
    return req(entry);
}

// What the exports reveal of a build area: the tracked ids, in id order.
function trackedPlayers(rsbuf: any, pid: number, maxPid: number): number[] {
    const out: number[] = [];
    for (let other = 1; other <= maxPid; other++) {
        if (rsbuf.hasPlayer(pid, other)) {
            out.push(other);
        }
    }
    return out;
}

function trackedNpcs(rsbuf: any, pid: number, nids: number): number[] {
    const out: number[] = [];
    for (let nid = 0; nid < nids; nid++) {
        if (rsbuf.hasNpc(pid, nid)) {
            out.push(nid);
        }
    }
    return out;
}

function phaseAt(sc: Scenario, tick: number): Phase {
    for (const ph of sc.phases) {
        if (tick < ph.until) {
            return ph;
        }
    }
    return sc.phases[sc.phases.length - 1];
}

function run(rsbuf: any, sc: Scenario) {
    const rng = new Rng(sc.seed);
    const pl: P[] = [];
    const np: N[] = [];
    for (let pid = 0; pid <= sc.maxPlayers; pid++) {
        pl.push({ live: false, x: 0, z: 0, level: 0, lastX: -1, lastZ: -1, lastLevel: -1, originX: 0, originZ: 0, appearance: new Uint8Array(0), lastAppearance: -1, needAppearance: false, faceEntity: -1, orientX: -1, orientZ: -1 });
    }
    for (let nid = 0; nid < sc.maxNpcs; nid++) {
        np.push({ live: false, x: 0, z: 0, level: 0, ntype: 0, faceEntity: -1, orientX: -1, orientZ: -1 });
    }

    // Three draws when the scenario has levels, two otherwise.
    const place = (e: { x: number; z: number; level: number }, level: boolean) => {
        e.x = CX + rng.n(2 * sc.spread + 1) - sc.spread;
        e.z = CZ + rng.n(2 * sc.spread + 1) - sc.spread;
        if (level) {
            e.level = sc.levels > 1 ? rng.n(sc.levels) : 0;
        }
    };

    const join = (pid: number) => {
        const p = pl[pid];
        rsbuf.addPlayer(pid);
        place(p, true);
        p.live = true;
        p.lastX = -1;
        p.lastZ = -1;
        p.lastLevel = -1;
        p.originX = p.x;
        p.originZ = p.z;
        p.appearance = new Uint8Array(0);
        p.lastAppearance = -1;
        p.needAppearance = true;
        p.faceEntity = -1;
        p.orientX = -1;
        p.orientZ = -1;
    };

    const spawn = (nid: number) => {
        const n = np[nid];
        n.ntype = rng.n(2000);
        rsbuf.addNpc(nid, n.ntype);
        place(n, true);
        n.live = true;
        n.faceEntity = -1;
        n.orientX = -1;
        n.orientZ = -1;
    };

    for (let pid = 1; pid <= sc.players; pid++) {
        join(pid);
    }
    for (let nid = 0; nid < sc.npcs; nid++) {
        spawn(nid);
    }

    const ticks: { probe: string; pi: string; ni: string }[] = [];
    const dump: string[] = [];

    for (let tick = 0; tick < sc.ticks; tick++) {
        const ph = phaseAt(sc, tick);

        for (let pid = 1; pid <= sc.maxPlayers; pid++) {
            if (pl[pid].live) {
                if (rng.n(1000) < ph.leave) {
                    rsbuf.removePlayer(pid);
                    pl[pid].live = false;
                }
            } else if (rng.n(1000) < ph.join) {
                join(pid);
            }
        }
        for (let nid = 0; nid < sc.maxNpcs; nid++) {
            if (np[nid].live) {
                if (rng.n(1000) < ph.npcLeave) {
                    rsbuf.removeNpc(nid);
                    np[nid].live = false;
                }
            } else if (rng.n(1000) < ph.npcJoin) {
                spawn(nid);
            }
        }

        for (let pid = 1; pid <= sc.maxPlayers; pid++) {
            const p = pl[pid];
            if (!p.live) {
                continue;
            }

            let tele = false;
            let jump = false;
            let walkDir = -1;
            let runDir = -1;
            const r = rng.n(1000);
            if (r < ph.tele) {
                place(p, false);
                tele = true;
                jump = rng.n(2) === 1;
            } else if (r < ph.tele + ph.far) {
                p.x = CX + 300 + rng.n(40);
                p.z = CZ + 300 + rng.n(40);
                tele = true;
                jump = true;
            } else if (r < ph.tele + ph.far + ph.walk) {
                walkDir = rng.n(8);
                p.x += DX[walkDir];
                p.z += DZ[walkDir];
                if (rng.n(3) === 0) {
                    runDir = rng.n(8);
                    p.x += DX[runDir];
                    p.z += DZ[runDir];
                }
            }
            if (rng.n(1000) < ph.level) {
                p.level = rng.n(4);
                tele = true;
            }
            const active = !(rng.n(1000) < ph.inactive);
            const visibility = rng.n(1000) < ph.hard ? 2 : 0;
            if (Math.abs(p.x - p.originX) > 36 || Math.abs(p.z - p.originZ) > 36) {
                p.originX = p.x;
                p.originZ = p.z;
            }

            let masks = 0;
            let faceX = -1, faceZ = -1;
            let damage = -1, damageType = -1, damage2 = -1, damageType2 = -1;
            let anim = -1, animDelay = -1;
            let say: string | null = null;
            let chat: Uint8Array | null = null;
            let color = 0, effect = 0, ignored = 0;
            let spot = -1, spotHeight = -1, spotDelay = -1;
            let exSX = -1, exSZ = -1, exEX = -1, exEZ = -1, exBegin = -1, exEnd = -1, exDir = -1;
            if (sc.mask > 0) {
                if (p.needAppearance || rng.n(1000) < sc.mask >> 2) {
                    masks |= 0x1;
                    p.appearance = randBytes(rng, 1 + rng.n(sc.appLen));
                    p.lastAppearance = tick + 1;
                    p.needAppearance = false;
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x2;
                    anim = rng.n(4000);
                    animDelay = rng.n(8);
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x4;
                    p.faceEntity = rng.n(4) === 0 ? -1 : rng.n(40000);
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x8;
                    say = randText(rng, rng.n(24));
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x10;
                    damage = rng.n(60);
                    damageType = rng.n(3);
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x20;
                    faceX = p.x * 2 + 1 + rng.n(9) - 4;
                    faceZ = p.z * 2 + 1 + rng.n(9) - 4;
                    p.orientX = faceX;
                    p.orientZ = faceZ;
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x40;
                    chat = randBytes(rng, rng.n(60));
                    color = rng.n(12);
                    effect = rng.n(3);
                    ignored = rng.n(3);
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x100;
                    spot = rng.n(1000);
                    spotHeight = rng.n(200);
                    spotDelay = rng.n(100);
                }
                if (rng.n(1000) < sc.mask >> 1) {
                    masks |= 0x200;
                    exSX = p.x;
                    exSZ = p.z;
                    exEX = p.x + rng.n(5) - 2;
                    exEZ = p.z + rng.n(5) - 2;
                    exBegin = rng.n(60);
                    exEnd = exBegin + rng.n(60);
                    exDir = rng.n(4);
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x400;
                    damage2 = rng.n(60);
                    damageType2 = rng.n(3);
                }
            }

            rsbuf.computePlayer(
                p.x, p.level, p.z, p.originX, p.originZ, pid, tele, jump, runDir, walkDir, visibility, active, masks,
                p.appearance, p.lastAppearance, p.faceEntity, faceX, faceZ, p.orientX, p.orientZ,
                damage, damageType, damage2, damageType2, 10 + (pid % 90), 99,
                anim, animDelay, say, chat, color, effect, ignored, spot, spotHeight, spotDelay,
                exSX, exSZ, exEX, exEZ, exBegin, exEnd, exDir
            );
        }

        for (let nid = 0; nid < sc.maxNpcs; nid++) {
            const n = np[nid];
            if (!n.live) {
                continue;
            }

            let tele = false;
            let jump = false;
            let walkDir = -1;
            let runDir = -1;
            const r = rng.n(1000);
            if (r < ph.npcTele) {
                place(n, false);
                tele = true;
                jump = rng.n(2) === 1;
            } else if (r < ph.npcTele + ph.npcWalk) {
                walkDir = rng.n(8);
                n.x += DX[walkDir];
                n.z += DZ[walkDir];
                if (rng.n(6) === 0) {
                    runDir = rng.n(8);
                    n.x += DX[runDir];
                    n.z += DZ[runDir];
                }
            }
            const active = !(rng.n(1000) < ph.npcInactive);

            let masks = 0;
            let faceX = -1, faceZ = -1;
            let damage = -1, damageType = -1, damage2 = -1, damageType2 = -1;
            let anim = -1, animDelay = -1;
            let say: string | null = null;
            let spot = -1, spotHeight = -1, spotDelay = -1;
            if (sc.mask > 0) {
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x1;
                    damage2 = rng.n(60);
                    damageType2 = rng.n(3);
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x2;
                    anim = rng.n(4000);
                    animDelay = rng.n(8);
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x4;
                    n.faceEntity = rng.n(4) === 0 ? -1 : rng.n(40000);
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x8;
                    say = randText(rng, rng.n(24));
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x10;
                    damage = rng.n(60);
                    damageType = rng.n(3);
                }
                if (rng.n(1000) < sc.mask >> 1) {
                    masks |= 0x20;
                    n.ntype = rng.n(2000);
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x40;
                    spot = rng.n(1000);
                    spotHeight = rng.n(200);
                    spotDelay = rng.n(100);
                }
                if (rng.n(1000) < sc.mask) {
                    masks |= 0x80;
                    faceX = n.x * 2 + 1 + rng.n(9) - 4;
                    faceZ = n.z * 2 + 1 + rng.n(9) - 4;
                    n.orientX = faceX;
                    n.orientZ = faceZ;
                }
            }

            rsbuf.computeNpc(
                n.x, n.level, n.z, nid, n.ntype, tele, runDir, walkDir, active, masks,
                n.faceEntity, faceX, faceZ, n.orientX, n.orientZ,
                damage, damageType, damage2, damageType2, 5 + (nid % 50), 60,
                anim, animDelay, say, spot, spotHeight, spotDelay
            );
        }

        const pis: Uint8Array[] = [];
        const nis: Uint8Array[] = [];
        let probe = '';
        for (let pid = 1; pid <= sc.observers; pid++) {
            const p = pl[pid];
            if (!p.live) {
                continue;
            }
            if (rng.n(1000) < ph.reconnect) {
                rsbuf.cleanupPlayerBuildArea(pid);
            }
            const dx = Math.abs(p.lastX - p.x);
            const dz = Math.abs(p.lastZ - p.z);
            const rebuild = p.lastLevel !== p.level;
            const pos = rng.n(sc.posMax + 1);
            const pi: Uint8Array = rsbuf.playerInfo(pos, pid, dx, dz, rebuild);
            // NPC_INFO follows PLAYER_INFO, so the pos it sees is that
            // packet's framed size: opcode + 2-byte length + payload.
            const ni: Uint8Array = rsbuf.npcInfo(3 + pi.length, pid, dx, dz, rebuild);
            pis.push(pi);
            nis.push(ni);

            probe += `${pid}|${trackedPlayers(rsbuf, pid, sc.maxPlayers).join(',')}|${trackedNpcs(rsbuf, pid, sc.maxNpcs).join(',')}\n`;
            if (dumpDir) {
                dump.push(`t${tick} p${pid} pi ${Buffer.from(pi).toString('hex')}`);
                dump.push(`t${tick} p${pid} ni ${Buffer.from(ni).toString('hex')}`);
            }
        }
        for (let nid = 0; nid < sc.maxNpcs; nid++) {
            if (np[nid].live) {
                probe += `n${nid}:${rsbuf.getNpcObservers(nid)}\n`;
            }
        }
        if (dumpDir) {
            dump.push(`t${tick} probe\n${probe}`);
        }

        ticks.push({ probe: sha([Buffer.from(probe)]), pi: sha(pis), ni: sha(nis) });

        rsbuf.cleanup();
        for (let pid = 1; pid <= sc.maxPlayers; pid++) {
            const p = pl[pid];
            p.lastX = p.x;
            p.lastZ = p.z;
            p.lastLevel = p.level;
        }
    }

    // Leave the module empty for the next scenario.
    for (let pid = 1; pid <= sc.maxPlayers; pid++) {
        rsbuf.removePlayer(pid);
    }
    for (let nid = 0; nid < sc.maxNpcs; nid++) {
        rsbuf.removeNpc(nid);
    }

    if (dumpDir) {
        writeFileSync(pathJoin(dumpDir, `${sc.name}.ts.txt`), dump.join('\n') + '\n');
    }
    return ticks;
}

// ---------------------------------------------------------------------------
// Cases: short hand-written scripts, one behaviour each. Unlike the scenarios
// their steps are written out in expected.json, with the bytes TS produced
// beside each one, so a case can be read without running anything.

// Player state for one tick. Twin: parityPlayerState in tsparity_test.go.
const PLAYER_DEFAULTS = {
    x: 3200, level: 0, z: 3200, originX: 3200, originZ: 3200, tele: false, jump: false, runDir: -1, walkDir: -1,
    visibility: 0, active: true, masks: 0, appearance: '', lastAppearance: -1, faceEntity: -1, faceX: -1, faceZ: -1,
    orientX: -1, orientZ: -1, damage: -1, damageType: -1, damage2: -1, damageType2: -1, hp: -1, baseHp: -1,
    anim: -1, animDelay: -1, say: null as string | null, chat: null as string | null, color: 0, effect: 0, ignored: 0,
    spot: -1, spotHeight: -1, spotDelay: -1, exact: null as number[] | null
};
type PlayerState = typeof PLAYER_DEFAULTS;

// Npc state for one tick. Twin: parityNpcState in tsparity_test.go.
const NPC_DEFAULTS = {
    x: 3200, level: 0, z: 3200, ntype: 1, tele: false, jump: false, runDir: -1, walkDir: -1, active: true, masks: 0,
    faceEntity: -1, faceX: -1, faceZ: -1, orientX: -1, orientZ: -1, damage: -1, damageType: -1, damage2: -1,
    damageType2: -1, hp: -1, baseHp: -1, anim: -1, animDelay: -1, say: null as string | null,
    spot: -1, spotHeight: -1, spotDelay: -1
};
type NpcState = typeof NPC_DEFAULTS;

type Step =
    | { op: 'addPlayer'; pid: number }
    | { op: 'removePlayer'; pid: number }
    | { op: 'addNpc'; nid: number; ntype: number }
    | { op: 'removeNpc'; nid: number }
    | { op: 'player'; pid: number; state: Partial<PlayerState> }
    | { op: 'npc'; nid: number; state: Partial<NpcState> }
    | { op: 'playerInfo' | 'npcInfo'; pos: number; pid: number; dx: number; dz: number; rebuild: boolean; note?: string; want?: string }
    | { op: 'tracked'; pid: number; want?: string }
    | { op: 'observers'; nid: number; want?: string }
    | { op: 'cleanup' };

interface Case {
    name: string;
    about: string;
    steps: Step[];
}

const hex = (bytes: Uint8Array) => Buffer.from(bytes).toString('hex');
const unhex = (s: string) => new Uint8Array(Buffer.from(s, 'hex'));

const addPlayer = (pid: number): Step => ({ op: 'addPlayer', pid });
const addNpc = (nid: number, ntype: number): Step => ({ op: 'addNpc', nid, ntype });
const player = (pid: number, state: Partial<PlayerState> = {}): Step => ({ op: 'player', pid, state });
const npc = (nid: number, state: Partial<NpcState> = {}): Step => ({ op: 'npc', nid, state });
const playerInfo = (pid: number, note?: string, pos = 0): Step => ({ op: 'playerInfo', pos, pid, dx: 0, dz: 0, rebuild: false, note });
const npcInfo = (pid: number, note?: string, pos = 0): Step => ({ op: 'npcInfo', pos, pid, dx: 0, dz: 0, rebuild: false, note });
const tracked = (pid: number): Step => ({ op: 'tracked', pid });
const cleanup: Step = { op: 'cleanup' };

const APPEARANCE = 0x1, ANIM = 0x2, FACE_ENTITY = 0x4, SAY = 0x8, CHAT = 0x40, EXACT_MOVE = 0x200;
const NPC_FACE_ENTITY = 0x4, NPC_SAY = 0x8;

const cases: Case[] = [
    {
        name: 'player-face-entity-on-add',
        about: 'A player that turned to face an entity on an earlier tick keeps facing it. The first observer to meet it in a tick is sent FACE_ENTITY (mask 0x24); a second observer in the same tick is not (mask 0x20).',
        steps: [
            addPlayer(1), addPlayer(2), addPlayer(3),
            player(1, { x: 3300 }), player(2, { x: 3310 }),
            player(3, { masks: FACE_ENTITY, faceEntity: 77 }),
            playerInfo(1), playerInfo(2), cleanup,
            player(1, { x: 3201 }), player(2, { x: 3202 }), player(3, { faceEntity: 77 }),
            playerInfo(1, 'first to meet player 3: mask 0x24, face entity 77, face coord'),
            playerInfo(2, 'second in the same tick: mask 0x20, face coord only'),
            cleanup,
            player(1, { x: 3201 }), player(2, { x: 3202, level: 1 }), player(3, { faceEntity: 77 }),
            playerInfo(2, 'player 2 changed level and lost them'), cleanup,
            player(1, { x: 3201 }), player(2, { x: 3202 }), player(3, { faceEntity: 77 }),
            playerInfo(2, 'back, and now first in its tick: mask 0x24')
        ]
    },
    {
        name: 'npc-face-entity-on-add',
        about: 'The same for an npc that keeps facing an entity: mask 0x84 for the first observer in a tick, 0x80 for the next.',
        steps: [
            addPlayer(1), addPlayer(2), addNpc(9, 40),
            player(1), player(2, { x: 3201 }), npc(9, { ntype: 40, x: 3205, faceEntity: 32769 }),
            npcInfo(1, 'first: mask 0x84'), npcInfo(2, 'second: mask 0x80'), cleanup
        ]
    },
    {
        name: 'npc-budget-stop',
        about: 'When the next npc does not fit, the entries simply stop. One terminator follows, from the end of the packet, because a block was written. pos is chosen so that exactly one of two npcs fits.',
        steps: [
            addPlayer(1), addNpc(5, 100), addNpc(6, 101),
            player(1), npc(5, { ntype: 100, x: 3201 }), npc(6, { ntype: 101, x: 3202 }),
            npcInfo(1, 'npc 5 is introduced, npc 6 is not; 13 one-bits appear once', 4990),
            tracked(1), cleanup,
            player(1), npc(5, { ntype: 100, x: 3201 }), npc(6, { ntype: 101, x: 3202 }),
            npcInfo(1, 'nothing fits and there are no blocks: no terminator at all', 4990),
            tracked(1)
        ]
    },
    {
        name: 'npc-add-budget-fits',
        about: 'At this pin the entry that introduces an npc is 35 bits (13-bit id) on the wire and in the budget check. Five npcs wait to be introduced; pos 4969 is the last position at which the fifth still fits.',
        steps: [
            addPlayer(1), addNpc(1, 1), addNpc(2, 1), addNpc(3, 1), addNpc(4, 1), addNpc(5, 1),
            player(1), npc(1), npc(2), npc(3), npc(4), npc(5),
            npcInfo(1, 'all five', 4969), tracked(1)
        ]
    },
    {
        name: 'npc-add-budget-stops',
        about: 'The same five npcs one byte later: at pos 4970 the fifth does not fit and waits for the next tick.',
        steps: [
            addPlayer(1), addNpc(1, 1), addNpc(2, 1), addNpc(3, 1), addNpc(4, 1), addNpc(5, 1),
            player(1), npc(1), npc(2), npc(3), npc(4), npc(5),
            npcInfo(1, 'four', 4970), tracked(1)
        ]
    },
    {
        name: 'player-budget-counts-pos',
        about: 'pos is charged to the PLAYER_INFO budget. Three idle players wait to be introduced; each costs 2 in the running count plus its 23-bit entry.',
        steps: [
            addPlayer(1), addPlayer(2), addPlayer(3), addPlayer(4),
            player(1), player(2, { x: 3201 }), player(3, { x: 3202 }), player(4, { x: 3203 }),
            playerInfo(1, 'pos 4985: two fit', 4985), tracked(1), cleanup,
            player(1), player(2, { x: 3201 }), player(3, { x: 3202 }), player(4, { x: 3203 }),
            playerInfo(1, 'pos 0: the third follows'), tracked(1)
        ]
    },
    {
        name: 'player-budget-charges-unwritten-blocks',
        about: 'A tracked player\'s block is charged to the running count even when it did not fit and was not written, and so is the allowance for a newcomer. Player 2 says something long (a 92-byte block); with pos 4902 the block does not fit, yet it leaves no room for player 3 either, whose own entry would otherwise fit easily.',
        steps: [
            addPlayer(1), addPlayer(2), addPlayer(3),
            player(1), player(2, { x: 3201 }), player(3, { x: 3300 }),
            playerInfo(1), cleanup,
            player(1), player(2, { x: 3201, masks: SAY, say: 'x'.repeat(90) }), player(3, { x: 3202 }),
            playerInfo(1, 'player 2 idles without its block; player 3 is not introduced', 4902), tracked(1), cleanup,
            player(1), player(2, { x: 3201, masks: SAY, say: 'x'.repeat(90) }), player(3, { x: 3202 }),
            playerInfo(1, 'pos 4800: the block is written and player 3 introduced', 4800), tracked(1)
        ]
    },
    {
        name: 'player-add-charged-by-allowance',
        about: 'Introducing a player is charged the renderer\'s allowance (mask header + cached appearance + 6) plus its update block, not the bytes written. Player 2 has a 100-byte appearance the observer already holds, so the block written is 5 bytes; it is still charged 108 and refused at pos 4890.',
        steps: [
            addPlayer(1), addPlayer(2),
            player(1), player(2, { x: 3201, masks: APPEARANCE, appearance: 'ab'.repeat(100), lastAppearance: 5 }),
            playerInfo(1, 'introduced with its appearance'), cleanup,
            player(1), player(2, { x: 3201, level: 1, appearance: 'ab'.repeat(100), lastAppearance: 5 }),
            playerInfo(1, 'gone to another level: removed'), cleanup,
            player(1), player(2, { x: 3201, appearance: 'ab'.repeat(100), lastAppearance: 5 }),
            playerInfo(1, 'back, pos 4890: refused', 4890), tracked(1), cleanup,
            player(1), player(2, { x: 3201, appearance: 'ab'.repeat(100), lastAppearance: 5 }),
            playerInfo(1, 'pos 4880: introduced, 5-byte block', 4880), tracked(1)
        ]
    },
    {
        name: 'player-appearance-already-held',
        about: 'A newcomer whose masks carry APPEARANCE is sent it only if the observer does not already hold that appearance; otherwise the bit is cleared from the block.',
        steps: [
            addPlayer(1), addPlayer(2),
            player(1), player(2, { x: 3201, masks: APPEARANCE, appearance: '0102030405', lastAppearance: 9 }),
            playerInfo(1, 'mask 0x21: appearance and face coord'), cleanup,
            player(1), player(2, { x: 3201, level: 1, appearance: '0102030405', lastAppearance: 9 }),
            playerInfo(1), cleanup,
            player(1), player(2, { x: 3201, masks: APPEARANCE | ANIM, appearance: '0102030405', lastAppearance: 9, anim: 800, animDelay: 1 }),
            playerInfo(1, 'mask 0x22: the appearance bit is gone, the anim stays')
        ]
    },
    {
        name: 'exact-move-is-relative-to-the-observer',
        about: 'EXACT_MOVE coordinates are scene-local to the client receiving them. Player 1 (map origin 3200) and player 2 (map origin 3264) both watch player 3 move from (3230, 3210) to (3238, 3212).',
        steps: [
            addPlayer(1), addPlayer(2), addPlayer(3),
            player(1, { x: 3228, z: 3210 }), player(2, { x: 3236, z: 3210, originX: 3264 }), player(3, { x: 3230, z: 3210 }),
            playerInfo(1), playerInfo(2), cleanup,
            player(1, { x: 3228, z: 3210 }), player(2, { x: 3236, z: 3210, originX: 3264 }),
            player(3, { x: 3230, z: 3210, masks: EXACT_MOVE | ANIM, anim: 7, animDelay: 1, exact: [3230, 3210, 3238, 3212, 10, 20, 3] }),
            playerInfo(1, 'coords 78, 58, 86, 60'), playerInfo(2, 'coords 14, 58, 22, 60'), playerInfo(3, 'the mover itself, origin 3200')
        ]
    },
    {
        name: 'own-chat-is-not-echoed',
        about: 'A player\'s block for its own client leaves CHAT out; other observers get it. Its own block is still counted at full size and still announced, so a player with nothing but chat sends itself an empty mask byte.',
        steps: [
            addPlayer(1), addPlayer(2),
            player(1), player(2, { x: 3201 }),
            playerInfo(1), playerInfo(2), cleanup,
            player(1, { masks: CHAT, chat: '68656c6c6f', color: 7, effect: 1, ignored: 2 }), player(2, { x: 3201 }),
            playerInfo(1, 'own client: mask byte 0x00 and nothing else'), playerInfo(2, 'observer: mask 0x40 and the message')
        ]
    },
    {
        name: 'empty-say',
        about: 'An empty string is still a SAY payload: just the newline.',
        steps: [
            addPlayer(1), addNpc(3, 10),
            player(1, { masks: SAY, say: '' }), npc(3, { ntype: 10, x: 3201, masks: NPC_SAY, say: '' }),
            playerInfo(1), npcInfo(1)
        ]
    },
    {
        name: 'npc-observers',
        about: 'An npc counts the players tracking it: up when introduced, down when dropped or when the player leaves.',
        steps: [
            addPlayer(1), addPlayer(2), addNpc(4, 20),
            player(1), player(2, { x: 3201 }), npc(4, { ntype: 20, x: 3202 }),
            npcInfo(1), npcInfo(2), { op: 'observers', nid: 4 }, cleanup,
            player(1), player(2, { x: 3201 }), npc(4, { ntype: 20, x: 3202, active: false }),
            npcInfo(1, 'inactive: dropped'), { op: 'observers', nid: 4 },
            { op: 'removePlayer', pid: 2 }, { op: 'observers', nid: 4 }
        ]
    }
];

function runCase(rsbuf: any, c: Case) {
    for (const step of c.steps) {
        switch (step.op) {
            case 'addPlayer':
                rsbuf.addPlayer(step.pid);
                break;
            case 'removePlayer':
                rsbuf.removePlayer(step.pid);
                break;
            case 'addNpc':
                rsbuf.addNpc(step.nid, step.ntype);
                break;
            case 'removeNpc':
                rsbuf.removeNpc(step.nid);
                break;
            case 'player': {
                const s = { ...PLAYER_DEFAULTS, ...step.state };
                const ex = s.exact ?? [-1, -1, -1, -1, -1, -1, -1];
                rsbuf.computePlayer(
                    s.x, s.level, s.z, s.originX, s.originZ, step.pid, s.tele, s.jump, s.runDir, s.walkDir, s.visibility, s.active, s.masks,
                    unhex(s.appearance), s.lastAppearance, s.faceEntity, s.faceX, s.faceZ, s.orientX, s.orientZ,
                    s.damage, s.damageType, s.damage2, s.damageType2, s.hp, s.baseHp, s.anim, s.animDelay,
                    s.say, s.chat === null ? null : unhex(s.chat), s.color, s.effect, s.ignored, s.spot, s.spotHeight, s.spotDelay,
                    ex[0], ex[1], ex[2], ex[3], ex[4], ex[5], ex[6]
                );
                break;
            }
            case 'npc': {
                const s = { ...NPC_DEFAULTS, ...step.state };
                rsbuf.computeNpc(
                    s.x, s.level, s.z, step.nid, s.ntype, s.tele, s.runDir, s.walkDir, s.active, s.masks,
                    s.faceEntity, s.faceX, s.faceZ, s.orientX, s.orientZ, s.damage, s.damageType, s.damage2, s.damageType2,
                    s.hp, s.baseHp, s.anim, s.animDelay, s.say, s.spot, s.spotHeight, s.spotDelay
                );
                break;
            }
            case 'playerInfo':
                step.want = hex(rsbuf.playerInfo(step.pos, step.pid, step.dx, step.dz, step.rebuild));
                break;
            case 'npcInfo':
                step.want = hex(rsbuf.npcInfo(step.pos, step.pid, step.dx, step.dz, step.rebuild));
                break;
            case 'tracked': {
                step.want = `players ${trackedPlayers(rsbuf, step.pid, 2047).join(',')} npcs ${trackedNpcs(rsbuf, step.pid, 8192).join(',')}`;
                break;
            }
            case 'observers':
                step.want = String(rsbuf.getNpcObservers(step.nid));
                break;
            case 'cleanup':
                rsbuf.cleanup();
                break;
        }
    }
    return c;
}

const version: string = JSON.parse(readFileSync(pathJoin(srcDir, 'package.json'), 'utf8')).version;
const out: any = { source: `@2004scape/rsbuf ${version} (wasm), the rsbuf build Engine-TS @${pin} depends on`, cases: [], scenarios: [] };
for (const c of cases) {
    out.cases.push(runCase(load(), c));
}
for (const sc of scenarios) {
    // A fresh module instance per scenario: its tables are module globals.
    const rsbuf = load();
    out.scenarios.push({ ...sc, expect: run(rsbuf, sc) });
}
// One line per tick record keeps the file diffable.
console.log(JSON.stringify(out, null, 1).replace(/\{\s*"probe": "(\w+)",\s*"pi": "(\w+)",\s*"ni": "(\w+)"\s*\}/g, '{ "probe": "$1", "pi": "$2", "ni": "$3" }'));
