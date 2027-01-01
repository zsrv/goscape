// Writes vectors.txt: what Engine-TS's route finder answers to some hundred
// thousand random questions about random worlds. vectors_test.go asks the
// same ones. Both draw them from the same random numbers, so the order of the
// draws is part of the format.
//
// In a checkout of Engine-TS with its packages installed:
//
//	node --import tsx <here>/vectors.mts <here>/vectors.txt
import { writeFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

const rf = await import(pathToFileURL(process.cwd() + '/src/engine/routefinder/index.ts').href);

// mulberry32
let state = 0;
function next(n: number): number {
    state = (state + 0x6d2b79f5) | 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) % n;
}

const BASE = 3200;
const SIZE = 72;
const SHAPES = [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 22, -1, -2];
const EXTRA = [0, 0, rf.CollisionFlag.NPC_OCC, rf.CollisionFlag.PLAYER_OCC, rf.CollisionFlag.BLOCK_NPC_AND_PLAYERS];
const at = () => BASE + next(SIZE);

function change(add: boolean) {
    const kind = next(16);
    const x = at();
    const z = at();
    const y = next(8) === 0 ? 1 : 0;
    const a = next(4);
    const b = next(4);
    const range = next(2) === 1;
    if (kind < 8) rf.changeWall(x, z, y, a, b, range, add);
    else if (kind < 11) rf.changeLoc(x, z, y, 1 + a, 1 + b, range, add);
    else if (kind < 13) rf.changeFloor(x, z, y, add);
    else if (kind === 13) rf.changeNpc(x, z, y, 1 + a, add);
    else if (kind === 14) rf.changePlayerOcc(x, z, y, 1, add);
    else if (b === 0) rf.changeBlock(x, z, y, 1 + a, add);
    else rf.changeRoof(x, z, y, add);
}

function world(seed: number) {
    state = seed;
    for (let y = 0; y < 2; y++) {
        for (let x = -8; x <= SIZE; x += 8) {
            for (let z = -8; z <= SIZE; z += 8) rf.deallocateIfPresent(BASE + x, BASE + z, y);
        }
        for (let x = 0; x < SIZE; x += 8) {
            for (let z = 0; z < SIZE; z += 8) {
                // A few zones are not part of the world.
                if (next(25) !== 0) rf.allocateIfAbsent(BASE + x, BASE + z, y);
            }
        }
    }
    const count = 60 + (seed % 6) * 140;
    for (let i = 0; i < count; i++) change(next(6) !== 0);
}

function bits(n: number, ask: () => boolean): string {
    let out = '';
    for (let i = 0; i < n; i += 4) {
        let v = 0;
        for (let j = 0; j < 4; j++) v |= ask() ? 1 << j : 0;
        out += v.toString(16);
    }
    return out;
}

const coords = (packed: Uint32Array) => Array.from(packed, c => (((c >>> 14) & 0x3fff) - BASE).toString(36) + '.' + ((c & 0x3fff) - BASE).toString(36)).join(' ');

function lists(n: number, ask: () => Uint32Array): string {
    const out: string[] = [];
    for (let i = 0; i < n; i++) out.push(coords(ask()));
    return out.join(',');
}

const lines: string[] = [];
for (let seed = 1; seed <= 12; seed++) {
    world(seed);
    let hash = 0x811c9dc5;
    for (let y = 0; y < 2; y++) {
        for (let x = BASE - 1; x <= BASE + SIZE; x++) {
            for (let z = BASE - 1; z <= BASE + SIZE; z++) {
                hash = Math.imul(hash ^ rf.default.collisionFlags.get(x, z, y), 0x01000193);
            }
        }
    }
    lines.push(`${seed} flags ${(hash >>> 0).toString(16)}`);

    lines.push(`${seed} reached ` + bits(20000, () => {
        const y = next(8) === 0 ? 1 : 0;
        const srcX = at();
        const srcZ = at();
        const srcSize = 1 + next(3);
        const destX = srcX + next(7) - 3;
        const destZ = srcZ + next(7) - 3;
        const width = 1 + next(3);
        const length = 1 + next(3);
        const angle = next(4);
        const shape = SHAPES[next(SHAPES.length)];
        const access = next(2) * next(16);
        return rf.reached(y, srcX, srcZ, destX, destZ, width, length, srcSize, angle, shape, access);
    }));

    lines.push(`${seed} step ` + bits(8000, () => {
        const y = next(8) === 0 ? 1 : 0;
        const x = at();
        const z = at();
        const dir = next(8);
        const d = dir < 4 ? dir : dir + 1; // not the tile itself
        const size = 1 + next(4);
        const extra = EXTRA[next(EXTRA.length)];
        const type = next(5);
        return rf.canTravel(y, x, z, (d % 3) - 1, Math.trunc(d / 3) - 1, size, extra, type);
    }));

    for (const [name, ask] of [['sight', rf.hasLineOfSight], ['walk', rf.hasLineOfWalk]] as const) {
        lines.push(`${seed} ${name} ` + bits(4000, () => {
            const srcX = at();
            const srcZ = at();
            const size = 1 + next(3);
            const destX = srcX + next(21) - 10;
            const destZ = srcZ + next(21) - 10;
            const width = 1 + next(3);
            const length = 1 + next(3);
            const extra = EXTRA[next(EXTRA.length)];
            return ask(0, srcX, srcZ, destX, destZ, size, size, width, length, extra);
        }));
    }

    lines.push(`${seed} route ` + lists(300, () => {
        const srcX = at();
        const srcZ = at();
        const destX = at();
        const destZ = at();
        const size = 1 + next(4);
        const width = 1 + next(3);
        const length = 1 + next(3);
        const angle = next(4);
        const shape = SHAPES[next(SHAPES.length)];
        const near = next(3) !== 0;
        const access = next(2) * next(16);
        const waypoints = next(4) === 0 ? 3 : 25;
        const type = next(5);
        return rf.findPath(0, srcX, srcZ, destX, destZ, size, width, length, angle, shape, near, access, waypoints, type);
    }));

    lines.push(`${seed} naive ` + lists(300, () => {
        const srcX = at();
        const srcZ = at();
        const size = 1 + next(3);
        const width = 1 + next(3);
        const length = 1 + next(3);
        // Never one on top of the other: then the way out is random.
        const apart = next(8);
        const destX = next(2) === 0 ? srcX + size + apart : srcX - width - apart;
        const destZ = srcZ + next(13) - 6;
        const extra = EXTRA[next(EXTRA.length)];
        const type = next(5);
        return rf.findNaivePath(0, srcX, srcZ, destX, destZ, size, size, width, length, extra, type);
    }));
}
writeFileSync(process.argv[2], lines.join('\n') + '\n');
