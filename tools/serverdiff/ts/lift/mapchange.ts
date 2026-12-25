// World.applyMapChanges on the running reference (@fba2f4a3): what the
// collision map, the locs, the npcs and the ground objs of the changed squares
// are after an edit, and after the edit is taken back. The edits give
// Lumbridge (50_50) the files of the square north of it, all four and one by
// one, so nearly everything in the square changes.
//
//   cd $SERVERDIFF_WORK/ts && node --import tsx lift/mapchange.ts > mapchange.txt
//
// modules/world/map_update_test.go makes the same edits and compares, with the
// output in modules/world/testdata/ts289_mapchange.txt.
import zlib from 'zlib';

import World from '#/engine/World.js';
import rsmod from '#/engine/routefinder/index.js';
import BlobStore from '#/io/BlobStore.js';

await World.start(false, false);

const store = new BlobStore('data/pack/server/maps', true);
const file = (part: string, xz: string) => store.get(`${part}${xz}`) ?? null;
const crc = (lines: string[]) => (zlib.crc32(lines.join('\n')) >>> 0).toString(16).padStart(8, '0');

function show(label: string): void {
    const flags: string[] = [];
    const locs: string[] = [];
    const objs: string[] = [];
    const npcs: string[] = [];
    let blocked = 0;
    for (let level = 0; level < 4; level++) {
        // eight tiles more on every side: a loc on the edge reaches over it
        for (let x = 50 * 64 - 8; x < 51 * 64 + 8; x++) {
            for (let z = 50 * 64 - 8; z < 51 * 64 + 8; z++) {
                const flag = rsmod.collisionFlags.get(x, z, level) >>> 0;
                blocked += flag === 0 ? 0 : 1;
                flags.push(flag.toString(16));
            }
        }
        for (let x = 50 * 64; x < 51 * 64; x += 8) {
            for (let z = 50 * 64; z < 51 * 64; z += 8) {
                const zone = World.gameMap.getZone(x, z, level);
                for (const loc of zone.getAllLocsUnsafe()) {
                    locs.push(`${loc.level} ${loc.x} ${loc.z} ${loc.type} ${loc.shape} ${loc.angle} ${loc.isActive}`);
                }
                for (const obj of zone.getAllObjsUnsafe()) {
                    objs.push(`${obj.level} ${obj.x} ${obj.z} ${obj.type} ${obj.count} ${obj.isActive}`);
                }
            }
        }
    }
    for (const npc of World.npcs) {
        if (npc.startX >> 6 === 50 && npc.startZ >> 6 === 50) {
            npcs.push(`${npc.nid} ${npc.type} ${npc.startLevel} ${npc.startX} ${npc.startZ}`);
        }
    }
    console.log(`${label}: ${blocked} tiles ${crc(flags)} | ${locs.length} locs ${crc(locs)} | ${objs.length} objs ${crc(objs)} | ${npcs.length} npcs ${crc(npcs)} | timer ${World.mapUpdateTick === -1 ? '-' : World.mapUpdateTick - World.currentTick}`);
}

const [A, B] = ['50_50', '50_51'];
const edit = (parts: string, from: string, to: string) => {
    const change: any = {};
    for (const p of parts) {
        change[p] = [file(p, from), file(p, to)];
    }
    World.applyMapChanges([[A, change]]);
    World.mapUpdatePlayers.clear();
};
show('start');
for (const parts of ['n', 'o', 'ml', 'mlno']) {
    edit(parts, A, B);
    show(`${parts} of ${B}`);
    World.mapUpdateTick = -1;
    edit(parts, B, A);
    show(`${parts} back`);
    World.mapUpdateTick = -1;
}
// the square leaves the map, and comes back
World.applyMapChanges([[A, { m: [file('m', A), null], l: [file('l', A), null], n: [file('n', A), null], o: [file('o', A), null] }]]);
show('gone');
World.applyMapChanges([[A, { m: [null, file('m', A)], l: [null, file('l', A)], n: [null, file('n', A)], o: [null, file('o', A)] }]]);
show('back');
process.exit(0);
