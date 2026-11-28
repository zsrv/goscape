// Npc.processRegen (Npc.ts:514-532 @3c16994c) RUN on the reference's own Npc
// class: on which turns a freshly constructed, wounded npc regains a level,
// and what its regen clock holds.
//
//   cd $SERVERDIFF_WORK/ts && bun run lift/npcregen.ts
//
// The output is the expected values of goscape's
// TestNpcRegen_FirstTurnThenEveryRegenRate (modules/world).
await import('#/engine/World.js'); // first: the engine's modules import each other through it
const { default: NpcType } = await import('#/cache/config/NpcType.js');
const { default: VarNpcType } = await import('#/cache/config/VarNpcType.js');
const { default: Npc } = await import('#/engine/entity/Npc.js');
const { NpcStat } = await import('#/engine/entity/NpcStat.js');
const { EntityLifeCycle } = await import('#/engine/entity/EntityLifeCycle.js');
const { MoveRestrict } = await import('#/engine/entity/MoveRestrict.js');
const { BlockWalk } = await import('#/engine/entity/BlockWalk.js');

NpcType.load('data/pack');
VarNpcType.load('data/pack');

const zero = NpcType.configs.find((t: any) => t.regenrate === 0);
for (const name of ['weaponsmaster', 'rat', 'man', ...(zero ? [zero.debugname] : [])]) {
    const type = NpcType.get(NpcType.getId(name));
    const npc = new Npc(0, 3200, 3200, type.size, type.size, EntityLifeCycle.RESPAWN, 1, type.id, MoveRestrict.NORMAL, BlockWalk.NPC);
    const clock0 = npc.regenClock;
    npc.levels[NpcStat.HITPOINTS] = 0;
    const turns: number[] = [];
    const clocks: number[] = [];
    let last = 0;
    for (let turn = 1; turn <= 3 * (type.regenrate || 100) + 2 && turns.length < 4; turn++) {
        (npc as any).processRegen();
        if (turn <= 3) clocks.push(npc.regenClock);
        if (npc.levels[NpcStat.HITPOINTS] !== last) {
            last = npc.levels[NpcStat.HITPOINTS];
            turns.push(turn);
        }
    }
    console.log(`${name}: regenrate ${type.regenrate}; new npc regenClock ${clock0}; hitpoints rise on turns ${turns.join(', ') || '(never)'}; regenClock after turns 1-3: ${clocks.join(', ')}`);
}
process.exit(0);
