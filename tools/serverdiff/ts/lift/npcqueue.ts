// The queue ids of NPC_QUEUE and NPC_WALKTRIGGER (NpcOps.ts:144-150, 483-490
// @e1dea19f) RUN on the reference's own handlers and Npc class: what each id
// from -1 to 21 does, down to the script that runs.
//
//   cd $SERVERDIFF_WORK/ts && bun run lift/npcqueue.ts > npcqueue.txt
//
// The output is modules/world/testdata/ts225_npcqueue.txt, which goscape's
// TestNpcQueueIDs_Reference replays.
await import('#/engine/World.js'); // first: the engine's modules import each other through it
const { default: NpcType } = await import('#/cache/config/NpcType.js');
const { default: VarNpcType } = await import('#/cache/config/VarNpcType.js');
const { default: Npc } = await import('#/engine/entity/Npc.js');
const { EntityLifeCycle } = await import('#/engine/entity/EntityLifeCycle.js');
const { MoveRestrict } = await import('#/engine/entity/MoveRestrict.js');
const { BlockWalk } = await import('#/engine/entity/BlockWalk.js');
const { CoordGrid } = await import('#/engine/CoordGrid.js');
const { default: ScriptProvider } = await import('#/engine/script/ScriptProvider.js');
const { default: ScriptRunner } = await import('#/engine/script/ScriptRunner.js');
const { default: ScriptFile } = await import('#/engine/script/ScriptFile.js');
const { default: ScriptState } = await import('#/engine/script/ScriptState.js');
const { default: ScriptPointer } = await import('#/engine/script/ScriptPointer.js');
const { ScriptOpcode } = await import('#/engine/script/ScriptOpcode.js');
const { default: ServerTriggerType } = await import('#/engine/script/ServerTriggerType.js');

NpcType.load('data/pack');
VarNpcType.load('data/pack');
ScriptProvider.load('data/pack');

const lookup: Map<number, any> = (ScriptProvider as any).scriptLookup;

console.log('# What the queue ids of NPC_QUEUE and NPC_WALKTRIGGER do at e1dea19f, RUN by');
console.log('# tools/serverdiff/ts/lift/npcqueue.ts. Tab-separated:');
console.log('#   command  queue id  ok or the message thrown  stored  trigger whose script ran (- none)');
console.log('# stored: for NPC_QUEUE the trigger number enqueued, for NPC_WALKTRIGGER the');
console.log('# npc\'s walktrigger. Every trigger number from 100 to 140 has a script of its own');
console.log('# here; "pack" lines say what the packed content has instead.');

// What the pack has for the trigger in front of AI_QUEUE1, which queue id 0 enqueues.
const before = ServerTriggerType.AI_QUEUE1 - 1;
let found = 0;
for (let id = 0; id < NpcType.count; id++) {
    const type = NpcType.get(id);
    if (ScriptProvider.getByTrigger(before, type.id, type.category)) found++;
}
const keyed = [...lookup.keys()].filter(k => (k & 0xff) === before).length;
console.log(['pack', before, `${ServerTriggerType[before]}`, `${keyed} scripts have a lookup key of this trigger`, `getByTrigger finds one for ${found} of ${NpcType.count} npc types`].join('\t'));
const used = [...lookup.keys()].filter(k => (k & 0xff) >= ServerTriggerType.AI_QUEUE1 && (k & 0xff) <= ServerTriggerType.AI_QUEUE20).map(k => (k & 0xff) - ServerTriggerType.AI_QUEUE1 + 1);
console.log(['pack', 'AI_QUEUE', 'the content has scripts for', [...new Set(used)].sort((a, b) => a - b).join(' '), ''].join('\t'));

// one script per trigger number, for any npc; a RETURN, and its run is noticed by its id
lookup.clear();
for (let trigger = 100; trigger <= 140; trigger++) {
    const f = new ScriptFile(trigger);
    f.info.scriptName = `[trigger${trigger},_]`;
    f.info.lookupKey = trigger;
    f.opcodes = [ScriptOpcode.RETURN];
    f.intOperands = [0];
    f.stringOperands = [''];
    lookup.set(trigger, f);
}
const ran: number[] = [];
const execute = ScriptRunner.execute;
(ScriptRunner as any).execute = (state: any) => {
    ran.push(state.script.id);
    return execute(state);
};

const type = NpcType.get(NpcType.getId('man'));
for (const command of ['NPC_QUEUE', 'NPC_WALKTRIGGER']) {
    for (let id = -1; id <= 21; id++) {
        const npc: any = new Npc(0, 3200, 3200, type.size, type.size, EntityLifeCycle.RESPAWN, 1, type.id, MoveRestrict.NORMAL, BlockWalk.NPC);
        npc.isActive = true;
        const script = new ScriptFile(1);
        script.opcodes = [(ScriptOpcode as any)[command]];
        script.intOperands = [0];
        script.stringOperands = [''];
        const state: any = new ScriptState(script);
        state.pc = 0;
        state._activeNpc = npc;
        state.pointerAdd(ScriptPointer.ActiveNpc);
        state.pushInt(id);
        state.pushInt(5); // the argument
        if (command === 'NPC_QUEUE') state.pushInt(0); // the delay
        npc.walktrigger = 7; // [ai_queue8]: so that -1 is seen to be stored
        ran.length = 0;
        let outcome = 'ok';
        let stored = '-';
        try {
            (ScriptRunner as any).HANDLERS[(ScriptOpcode as any)[command]](state);
            if (command === 'NPC_QUEUE') {
                stored = [...npc.queue.all()].map((r: any) => r.queueId).join(',');
                npc.processQueue();
            } else {
                stored = String(npc.walktrigger);
                npc.waypoints[0] = CoordGrid.packCoord(0, 3201, 3200);
                npc.waypointIndex = 0;
                npc.updateMovement();
            }
        } catch (e: any) {
            outcome = e.message;
        }
        console.log([command, id, outcome, stored, ran.length ? ran.join(',') : '-'].join('\t'));
    }
}
process.exit(0);
