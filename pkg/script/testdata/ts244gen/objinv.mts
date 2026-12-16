// ObjOps / InvOps: every obj and inv command, with nothing bound, with a
// player, with protected access, and with both players.
//
// The INPUTS are the rows of the vector file itself, which must be in the
// output directory — the sections ("# mode ...",
// "# world members false", "# stock ...", "# stock2 ...", "# zoned N") and the first three fields of every
// line (COMMAND|arguments|obj or -). Each is run again on the real handler
// and written back with what it did: the outcome class and, for a throw, the
// thrown message. To add a case, add its row (outcome left empty) and
// regenerate.
import fs from 'fs';

// the harness first: engine modules must load after World
import { resetHeader, noteThrow, mkFixture, worldStub, ScriptOpcode, Environment, CoordGrid, FIX, W, World, Obj, EntityLifeCycle } from './harness.mts';
import InvOps from '#/engine/script/handlers/InvOps.js';
import ObjOps from '#/engine/script/handlers/ObjOps.js';
import InvType from '#/cache/config/InvType.js';
import ObjType from '#/cache/config/ObjType.js';

const handlers: any = { ...InvOps, ...ObjOps };
const TOK: Record<string, number> = { P: 0, R: 94, S: 1, X: 99999, N: -1, G: 114, D: 79, M: 3, C: CoordGrid.packCoord(0, 3200, 3200), A: 1 };
const SETUP: Record<string, string> = { none: '', player: 'p', protected: 'pP', both: 'pPqQ', pair: 'pq', first: 'pPq', second: 'pqQ' };

function classOf(msg: string): string {
    if (/^Required pointer: (Protected)?ActivePlayer|null active_player|player is null/.test(msg)) return 'player';
    if (/null active_obj/.test(msg)) return 'activeobj';
    if (/requires protected access/.test(msg)) return 'protect';
    if (/dummy/.test(msg)) return 'dummy';
    let m = /An input for an? (\w+) type was not valid/.exec(msg);
    if (m) return 'bad:' + m[1].toLowerCase();
    m = /An input for an? (\w+) was out of range/.exec(msg);
    if (m) return 'bad:' + m[1].toLowerCase();
    if (/input number was null/.test(msg)) return 'null';
    if (/\$count is out of range/.test(msg)) return 'size';
    if (/Invalid (from |to |begin)?[sS]lot/.test(msg)) return 'slot';
    if (/is empty|Invalid from obj was null/.test(msg)) return 'empty';
    if (/Invalid inventory type/.test(msg)) return 'noinv';
    if (/inv is null/.test(msg)) return 'invnull';
    return 'other';
}

export function objInvOps(dir: string) {
    const file = `${dir}/ts244_objinv_vectors.txt`;
    resetHeader();
    // World.addObj / removeObj / getObj answer nothing: no obj is on the ground
    for (const name of ['addObj', 'removeObj', 'getObj']) worldStub[name] = () => null;
    let mode = '';
    let members = true;
    let stock: [string, number, string, number][] = []; // inv token, slot, obj token, count — of active_player
    let stock2: [string, number, string, number][] = []; // and of active_player2
    const out: string[] = [];
    let ran = 0;
    let zoned = 0; // "# zoned N": OBJ_FINDALLZONE has run on a zone with one obj in it, N ticks ago
    let headerDone = false;
    const names = [
        ...['P', 'R', 'S'].map(t => `#name inv ${t} ${InvType.get(TOK[t]).debugname}`),
        ...['G', 'D', 'M'].map(t => `#name obj ${t} ${ObjType.get(TOK[t]).debugname}`)
    ];
    for (const line of fs.readFileSync(file, 'utf8').split('\n')) {
        if (line.startsWith('#name ')) continue;
        if (line.startsWith('# mode ')) {
            if (!headerDone) {
                out.push(...names);
                headerDone = true;
            }
            mode = line.slice(7);
            members = true;
            stock = [];
            stock2 = [];
            zoned = 0;
            out.push(line);
            continue;
        }
        if (line === '# world members false') {
            members = false;
            out.push(line);
            continue;
        }
        if (line.startsWith('# zoned ')) {
            zoned = parseInt(line.slice(8)) + 1;
            out.push(line);
            continue;
        }
        const st = /^# stock(2?) (.*)$/.exec(line);
        if (st) {
            // "# stock P:0=G*5 R:3=M*1": what active_player's inventories hold from here on;
            // "# stock2 ...": active_player2's
            const items = st[2]
                .split(' ')
                .filter(x => x)
                .map(x => {
                    const m = /^(\w+):(\d+)=(\w+)\*(\d+)$/.exec(x);
                    if (!m) throw new Error('bad stock ' + x);
                    return [m[1], parseInt(m[2]), m[3], parseInt(m[4])] as [string, number, string, number];
                });
            if (st[1]) stock2 = items;
            else stock = items;
            out.push(line);
            continue;
        }
        if (line === '' || line.startsWith('#')) {
            out.push(line);
            continue;
        }
        const f = line.split('|');
        const [op, args, obj] = f;
        if (!(op in ScriptOpcode)) throw new Error('no opcode ' + op);
        FIX.objType = TOK.G;
        const dotted = op.startsWith('.');
        const fx = mkFixture({ op, operand: dotted ? 1 : 0, setup: SETUP[mode] + (obj === 'obj' ? 'o' : '') });
        (Environment as any).NODE_MEMBERS = members;
        // every call starts from empty inventories — the world's shared one too — and an
        // active_obj on the fixture's own tile
        W.getInventory(TOK.S)?.removeAll();
        if (fx.O1) {
            fx.O1.x = 3200;
            fx.O1.z = 3200;
        }
        if (fx.P1) for (const [inv, slot, o, count] of stock) fx.P1.getInventory(TOK[inv]).set(slot, { id: TOK[o], count });
        if (fx.P2) for (const [inv, slot, o, count] of stock2) fx.P2.getInventory(TOK[inv]).set(slot, { id: TOK[o], count });
        const state = fx.state;
        if (zoned) {
            const o: any = new Obj(0, 3200, 3200, EntityLifeCycle.DESPAWN, TOK.G, 3);
            o.isActive = true;
            (World as any).gameMap.getZone(3200, 3200, 0).objs.addTail(o);
            state.pushInt(TOK.C);
            handlers[ScriptOpcode.OBJ_FINDALLZONE](state);
            (World as any).currentTick += zoned - 1;
        }
        for (const a of args === '' ? [] : args.split(',')) {
            const v = a in TOK ? TOK[a] : parseInt(a);
            if (Number.isNaN(v)) throw new Error('bad argument ' + a + ' in ' + line);
            state.pushInt(v);
        }
        let outcome = '';
        let message = '';
        try {
            handlers[(ScriptOpcode as any)[op]](state);
            outcome = 'ok';
            if (mode === 'none') {
                // what is left on the stacks; with a player it depends on what the inventories hold
                const left = [...state.intStack.slice(0, state.isp).map((v: any) => (v === TOK.G ? 'G' : String(v ?? 0))), ...state.stringStack.slice(0, state.ssp).map(() => 'str')];
                outcome = `ok[${left.join(' ')}]`;
            }
        } catch (e: any) {
            message = String(e?.message ?? e);
            noteThrow(e);
            outcome = classOf(message);
        }
        if (message.includes('|') || message.includes('\n')) throw new Error('separator in message: ' + message);
        // with stock, what the inventories hold after the call: active_player's P and R,
        // active_player2's P and R, the shared S
        const stocked = stock.length > 0 || stock2.length > 0;
        const holds = (inv: any) => (inv ? inv.items.map((it: any, slot: number) => (it ? `${slot}=${it.id}*${it.count}` : '')).filter((x: string) => x).join(' ') : '');
        const held = [fx.P1?.getInventory(TOK.P), fx.P1?.getInventory(TOK.R), fx.P2?.getInventory(TOK.P), fx.P2?.getInventory(TOK.R), W.getInventory(TOK.S)].map(holds).join(';');
        out.push([op, args, obj, outcome, ...(message || stocked ? [message] : []), ...(stocked ? [held] : [])].join('|'));
        ran++;
    }
    fs.writeFileSync(file, out.join('\n'));
    console.log(`ts244_objinv_vectors.txt: ${ran} calls, ${Object.keys(handlers).length} opcodes`);
}
