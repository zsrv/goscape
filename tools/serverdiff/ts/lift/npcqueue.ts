// npc_queue and npc_walktrigger at the two ends of their queue number, and a
// hunt's find_newmode=queueN, RUN on the reference's own Npc, ScriptProvider (the packed content's scripts),
// ScriptRunner and command handlers.
//
//   cd $SERVERDIFF_WORK/ts && bun run lift/npcqueue.ts
//
// For every number: what the command did (the script's end, its error), what
// it left on the npc, then — after the npc's queue has run, or the npc has
// taken a step — which trigger was looked up, and for how many of the
// content's npc types a script answers it. The output is
// modules/world/testdata/ts244_npcqueue.txt, which goscape's
// TestNpcQueueNumber_Reference replays.
await import('#/engine/World.js'); // first: the engine's modules import each other through it
const { default: ScriptRunner } = await import('#/engine/script/ScriptRunner.js');
const { default: ScriptProvider } = await import('#/engine/script/ScriptProvider.js');
const { default: ScriptFile } = await import('#/engine/script/ScriptFile.js');
const { ScriptOpcodeMap } = await import('#/engine/script/ScriptOpcode.js');
const { default: ServerTriggerType } = await import('#/engine/script/ServerTriggerType.js');
const { default: Npc } = await import('#/engine/entity/Npc.js');
const { EntityLifeCycle } = await import('#/engine/entity/EntityLifeCycle.js');
const { default: NpcType } = await import('#/cache/config/NpcType.js');
const { default: HuntType } = await import('#/cache/config/HuntType.js');
const { NpcMode } = await import('#/engine/entity/NpcMode.js');
const { default: VarNpcType } = await import('#/cache/config/VarNpcType.js');

NpcType.load('data/pack');
VarNpcType.load('data/pack');
HuntType.load('data/pack');
ScriptProvider.load('data/pack');

const EXEC: Record<string, string> = { '-1': 'ABORTED', '1': 'FINISHED' };
const types = NpcType.configs.map((t: any) => NpcType.get(t.id));
const real = ScriptProvider.getByTrigger;
const answered = (trigger: number) => types.filter((t: any) => real.call(ScriptProvider, trigger, t.id, t.category)).length;

function script(ops: [string, number][]) {
    const f: any = new ScriptFile(900000);
    f.info.scriptName = '[proc,lift]';
    f.opcodes = ops.map(([o]) => ScriptOpcodeMap.get(o)!);
    f.intOperands = ops.map(([, v]) => v);
    f.stringOperands = ops.map(() => '');
    return f;
}

console.log('# Written by tools/serverdiff/ts/lift/npcqueue.ts, RUN on the reference. Columns:');
console.log("# command | the script's end and its error | on the npc afterwards | trigger looked up when it fires | npc types with a script for it");
for (const n of [-1, 0, 1, 2, 19, 20, 21]) {
    for (const command of ['npc_queue', 'npc_walktrigger']) {
        const npc: any = new Npc(0, 3200, 3200, 1, 1, EntityLifeCycle.RESPAWN, 1, 0, types[0].moverestrict, types[0].blockwalk);
        npc.isActive = true;
        const push: [string, number] = ['PUSH_CONSTANT_INT', 0];
        const code: [string, number][] = [['PUSH_CONSTANT_INT', n], ['PUSH_CONSTANT_INT', 7], ...(command === 'npc_queue' ? [push] : []), [command.toUpperCase(), 0], ['RETURN', 0]];
        const said: string[] = [];
        const quiet = console.error;
        console.error = (m: string) => said.push(String(m));
        const exec = ScriptRunner.execute(ScriptRunner.init(script(code), npc));
        console.error = quiet;
        const error = said.find(m => m.startsWith('script error: ')) ?? '';
        const left = command === 'npc_queue' ? 'queue [' + [...npc.queue.all()].map((r: any) => `${r.queueId} delay ${r.delay} arg ${r.lastInt}`).join(', ') + ']' : `walktrigger ${npc.walktrigger} arg ${npc.walktriggerArg}`;
        const looked: number[] = [];
        (ScriptProvider as any).getByTrigger = (trigger: number) => {
            looked.push(trigger);
            return undefined;
        };
        if (command === 'npc_queue') {
            npc.processQueue();
        } else {
            npc.queueWaypoint(3202, 3200);
            npc.updateMovement();
        }
        (ScriptProvider as any).getByTrigger = real;
        const name = (t: number) => `${t} ${(ServerTriggerType as any)[t] ?? ''}`.trim();
        console.log([`${command}(${n})`, EXEC[String(exec)] + (error ? ' ' + JSON.stringify(error) : ''), left, looked.map(name).join(', ') || '-', looked.length ? answered(looked[0]) : '-'].join(' | '));
    }
}
// the other way to an ai_queue script: a hunt whose find_newmode is a queue
// runs the trigger at once (Npc.consumeHuntTarget)
for (const n of [1, 19, 20]) {
    const npc: any = new Npc(0, 3200, 3200, 1, 1, EntityLifeCycle.RESPAWN, 1, 0, types[0].moverestrict, types[0].blockwalk);
    npc.isActive = true;
    const hunt = HuntType.configs.findIndex((h: any) => h.findNewMode === (NpcMode as any).QUEUE1 + n - 1);
    if (hunt === -1) throw new Error('no hunt with find_newmode=queue' + n);
    npc.huntMode = hunt;
    npc.huntTarget = npc;
    const looked: number[] = [];
    (ScriptProvider as any).getByTrigger = (trigger: number) => {
        looked.push(trigger);
        return undefined;
    };
    npc.consumeHuntTarget();
    (ScriptProvider as any).getByTrigger = real;
    console.log([`find_newmode=queue${n}`, '-', '-', `${looked[0]} ${(ServerTriggerType as any)[looked[0]]}`, answered(looked[0])].join(' | '));
}
process.exit(0);
