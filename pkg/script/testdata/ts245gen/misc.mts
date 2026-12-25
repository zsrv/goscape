// Messages of conditions the per-call vectors do not set up: an iterator
// asked for its next entity on a later tick than it was made on, with an
// entity still to give; NPC_ADD when every npc id is taken. One line each in
// ts245_misc_errors.txt: COMMAND <tab> how it was provoked <tab> message.
import fs from 'fs';

import NpcOps from '#/engine/script/handlers/NpcOps.js';
import LocOps from '#/engine/script/handlers/LocOps.js';
import ObjOps from '#/engine/script/handlers/ObjOps.js';
import PlayerOps from '#/engine/script/handlers/PlayerOps.js';
import { mkFixture, CoordGrid, FIX, Obj, World, W, ScriptOpcode, EntityLifeCycle } from './harness.mts';

export function miscErrors(dir: string) {
    const out: string[] = [];
    const coord = CoordGrid.packCoord(FIX.level, FIX.x, FIX.z);
    const thrown = (fn: () => void): string => {
        try {
            fn();
        } catch (e: any) {
            return String(e?.message ?? e);
        }
        throw new Error('did not throw');
    };
    // the bound entities take their places in the world
    const place = (fx: any) => {
        for (const p of [fx.P1, fx.P2]) {
            if (p) {
                World.gameMap.getZone(p.x, p.z, p.level).enter(p);
                W.playerLoop.add(BigInt(p.slot), p);
            }
        }
        for (const n of [fx.N1, fx.N2]) {
            if (n) {
                W.npcs.set(n.nid, n);
                World.gameMap.getZone(n.x, n.z, n.level).enter(n);
            }
        }
        for (const l of [fx.L1, fx.L2]) if (l) World.gameMap.getZone(l.x, l.z, l.level).addStaticLoc(l);
    };
    const stale = (command: string, maker: string, setup: string, handlers: any, args: number[]) => {
        const fx = mkFixture({ op: command, setup });
        place(fx);
        if (setup.includes('o')) {
            const o: any = new Obj(FIX.level, FIX.x, FIX.z, EntityLifeCycle.RESPAWN, FIX.objType, 1);
            World.gameMap.getZone(o.x, o.z, o.level).addStaticObj(o);
        }
        for (const a of args) fx.state.pushInt(a);
        handlers[(ScriptOpcode as any)[maker]](fx.state);
        World.currentTick++;
        out.push([command, `${maker}, one tick later`, thrown(() => handlers[(ScriptOpcode as any)[command]](fx.state))].join('\t'));
    };
    stale('NPC_FINDNEXT', 'NPC_FINDALLZONE', 'n', NpcOps, [coord]);
    stale('NPC_FINDNEXT', 'NPC_FINDALLANY', 'n', NpcOps, [coord, 5, 0]);
    stale('NPC_FINDNEXT', 'NPC_HUNTALL', 'n', NpcOps, [coord, 5, 0]);
    stale('HUNTNEXT', 'HUNTALL', 'p', PlayerOps, [coord, 5, 0]);
    stale('LOC_FINDNEXT', 'LOC_FINDALLZONE', 'l', LocOps, [coord]);
    stale('OBJ_FINDNEXT', 'OBJ_FINDALLZONE', 'o', ObjOps, [coord]);
    {
        const fx = mkFixture({ op: 'NPC_ADD', setup: '' });
        const ids: any = W.npcs.ids;
        const saved = ids.slice();
        ids.fill(0);
        fx.state.pushInt(coord);
        fx.state.pushInt(FIX.npcType);
        fx.state.pushInt(100);
        out.push(['NPC_ADD', 'every npc id taken', thrown(() => NpcOps[ScriptOpcode.NPC_ADD](fx.state))].join('\t'));
        for (let i = 0; i < saved.length; i++) ids[i] = saved[i];
    }
    fs.writeFileSync(`${dir}/ts245_misc_errors.txt`, out.join('\n') + '\n');
    console.log(`ts245_misc_errors.txt: ${out.length} lines`);
}
