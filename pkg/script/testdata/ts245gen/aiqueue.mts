// The ends of the npc queue range: what NPC_QUEUE and NPC_WALKTRIGGER do with
// queue ids around 0 and 20, and what becomes of them when the npc's turn
// comes. Each line of ts245_aiqueue.txt is one script — the command with the
// id, argument 7 and (npc_queue) delay 0 — run through the pin's
// ScriptRunner.execute on a real Npc, then the npc's own processQueue /
// updateMovement:
//
//   COMMAND  id  message  stored  asked
//
//   message  the first line of the error printed, "" when the script finished
//   stored   npc_queue: the triggers on the npc's queue; npc_walktrigger: npc.walktrigger
//   asked    the trigger handed to ScriptProvider.getByTrigger afterwards and
//            the script found, e.g. "117=[ai_queue1,_]"; "-" when none was asked for
//
// Every trigger from AI_QUEUE1 to AI_QUEUE20 has a global script here. The
// "#pack" line counts the content's own scripts under trigger 116 (QUEUE, one
// below AI_QUEUE1) that a lookup by trigger can find.
import fs from 'fs';

import ServerTriggerType from '#/engine/script/ServerTriggerType.js';
import { World, ScriptOpcode, ScriptFile, ScriptProvider, Npc, EntityLifeCycle } from './harness.mts';
import ScriptRunner from '#/engine/script/ScriptRunner.js';
import * as C from './cfgs.mts';

export function aiQueue(dir: string) {
    const P: any = ScriptProvider;
    const TT: any = ServerTriggerType;
    const op: any = ScriptOpcode;
    const real: Map<number, ScriptFile> = P.scriptLookup;
    const out: string[] = [`#pack ${[...real.keys()].filter(k => (k & 0xff) === TT.QUEUE).length}`];
    P.scriptLookup = new Map();
    for (let t = TT.AI_QUEUE1; t <= TT.AI_QUEUE20; t++) {
        const f: any = new ScriptFile(910000 + t);
        f.info.scriptName = `[ai_queue${t - TT.AI_QUEUE1 + 1},_]`;
        f.opcodes = [op.RETURN];
        f.intOperands = [0];
        f.stringOperands = [''];
        P.scriptLookup.set(t, f);
    }
    const type = C.all<any>(C.NpcType).find(n => n.moverestrict === 0 && n.size === 1);
    let asked: string[] = [];
    const get = P.getByTrigger;
    P.getByTrigger = (t: number, ...rest: number[]) => {
        const s = get.call(P, t, ...rest);
        asked.push(`${t}=${s ? s.name : 'none'}`);
        return s;
    };
    for (const command of ['NPC_QUEUE', 'NPC_WALKTRIGGER']) {
        for (const id of [-1, 0, 1, 19, 20, 21]) {
            const npc: any = new Npc(0, 3200, 3200, 1, 1, EntityLifeCycle.RESPAWN, 1, type.id, type.blockwalk);
            npc.isActive = true;
            const f: any = new ScriptFile(900000);
            f.info.scriptName = '[proc,q]';
            const args = command === 'NPC_QUEUE' ? [id, 7, 0] : [id, 7];
            f.opcodes = [...args.map(() => op.PUSH_CONSTANT_INT), op[command], op.RETURN];
            f.intOperands = [...args, 0, 0];
            f.stringOperands = f.opcodes.map(() => '');
            const printed: string[] = [];
            const real2 = console.error;
            console.error = (...a: any[]) => {
                // printError: a time stamp, a level, "NPC <name> (nid N) script error: ..."
                printed.push(String(a[2]).split('\n')[0].replace(/^NPC .* \(nid 1\) /, ''));
            };
            try {
                ScriptRunner.execute(ScriptRunner.init(f, npc));
            } finally {
                console.error = real2;
            }
            asked = [];
            let stored: string;
            if (command === 'NPC_QUEUE') {
                stored = [...npc.queue.all()].map((r: any) => r.queueId).join(',');
                npc.processQueue();
            } else {
                stored = String(npc.walktrigger);
                npc.queueWaypoint(3201, 3200);
                npc.updateMovement();
            }
            out.push([command, id, printed[0] ?? '', stored, asked.join(' ') || '-'].join('\t'));
        }
    }
    P.getByTrigger = get;
    P.scriptLookup = real;
    fs.writeFileSync(`${dir}/ts245_aiqueue.txt`, out.join('\n') + '\n');
    console.log(`ts245_aiqueue.txt: ${out.length} lines at tick ${World.currentTick}`);
}
