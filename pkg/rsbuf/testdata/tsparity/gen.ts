// Generates the expected values for pkg/rsbuf's parity test by running the
// rsbuf build Engine-TS uses at this branch's pin over scripted scenarios.
//
// At the 245.2 pin (Engine-TS 3c16994c) rsbuf is not in the TS tree: it is the
// @2004scape/rsbuf crate, compiled to wasm and pulled in as a dependency
// (package.json: "@2004scape/rsbuf": "^244.1.0", lockfile 244.1.0). The generator therefore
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

            const seenPlayers: number[] = [];
            for (let other = 1; other <= sc.maxPlayers; other++) {
                if (rsbuf.hasPlayer(pid, other)) {
                    seenPlayers.push(other);
                }
            }
            const seenNpcs: number[] = [];
            for (let nid = 0; nid < sc.maxNpcs; nid++) {
                if (rsbuf.hasNpc(pid, nid)) {
                    seenNpcs.push(nid);
                }
            }
            probe += `${pid}|${seenPlayers.join(',')}|${seenNpcs.join(',')}\n`;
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

const version: string = JSON.parse(readFileSync(pathJoin(srcDir, 'package.json'), 'utf8')).version;
const out: any = { source: `@2004scape/rsbuf ${version} (wasm), the rsbuf build Engine-TS @${pin} depends on`, scenarios: [] };
for (const sc of scenarios) {
    // A fresh module instance per scenario: its tables are module globals.
    const rsbuf = load();
    out.scenarios.push({ ...sc, expect: run(rsbuf, sc) });
}
console.log(JSON.stringify(out, null, 1));
