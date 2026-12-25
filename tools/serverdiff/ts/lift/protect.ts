// The life of the protected-access pointers of a script state
// (ScriptPointer.ProtectedActivePlayer / ProtectedActivePlayer2), RUN on the
// reference's own Player, Npc, World, ScriptRunner and command handlers:
// which pointers a state holds after each kind of suspension and resume, and
// what the commands that test them then do.
//
//   cd $SERVERDIFF_WORK/ts && node --import tsx lift/protect.ts
//
// Scripts are assembled here, instruction by instruction; P and Q are two
// players in the world, N an npc. Each line of output is one case, with the
// script it ran: see the header the script prints. The output is
// modules/world/testdata/ts254_protect.txt, which goscape's
// TestProtectedAccess_ReferenceLifeCycle replays.
await import('#/engine/World.js'); // first: the engine's modules import each other through it
const { default: World } = await import('#/engine/World.js');
const { default: ScriptRunner } = await import('#/engine/script/ScriptRunner.js');
const { default: ScriptState } = await import('#/engine/script/ScriptState.js');
const { default: ScriptFile } = await import('#/engine/script/ScriptFile.js');
const { ScriptOpcodeMap } = await import('#/engine/script/ScriptOpcode.js');
const { default: Player } = await import('#/engine/entity/Player.js');
const { default: Npc } = await import('#/engine/entity/Npc.js');
const { EntityLifeCycle } = await import('#/engine/entity/EntityLifeCycle.js');
const { MoveRestrict } = await import('#/engine/entity/MoveRestrict.js');
const { BlockWalk } = await import('#/engine/entity/BlockWalk.js');
const { default: VarPlayerType } = await import('#/cache/config/VarPlayerType.js');
const { default: VarNpcType } = await import('#/cache/config/VarNpcType.js');
const { default: NpcType } = await import('#/cache/config/NpcType.js');
const { default: InvType } = await import('#/cache/config/InvType.js');
const { default: ObjType } = await import('#/cache/config/ObjType.js');
const { default: ScriptVarType } = await import('#/cache/config/ScriptVarType.js');

VarPlayerType.load('data/pack');
VarNpcType.load('data/pack');
NpcType.load('data/pack');
InvType.load('data/pack');
ObjType.load('data/pack');

// a protected int varp and an unprotected one, and a protected inventory
let PROT = -1,
    FREE = -1;
for (let i = 0; i < VarPlayerType.count; i++) {
    const v = VarPlayerType.get(i);
    if (v.type !== ScriptVarType.STRING && v.protect && PROT < 0) PROT = i;
    if (v.type !== ScriptVarType.STRING && !v.protect && FREE < 0) FREE = i;
}
let INV = -1;
for (let i = 0; i < InvType.count && INV < 0; i++) {
    const t = InvType.get(i);
    if (t.protect && t.scope !== InvType.SCOPE_SHARED) INV = i;
}

type Ins = [string, (number | string)?];
const SECOND = 1 << 16;
function script(name: string, code: Ins[], sym: Record<string, number>) {
    const s = new ScriptFile(900000);
    s.info.scriptName = name;
    s.info.sourceFilePath = 'lift/protect.rs2';
    s.info.pcs = Int32Array.of(0);
    s.info.lines = Int32Array.of(1);
    s.opcodes = Uint16Array.from(code, ([op]) => {
        const id = ScriptOpcodeMap.get(op);
        if (id === undefined) throw new Error('no opcode ' + op);
        return id;
    });
    s.intOperands = Int32Array.from(code, ([, operand]) => (typeof operand === 'string' ? sym[operand] : (operand ?? 0)));
    return s;
}

const exec: Record<number, string> = {};
for (const k of ['ABORTED', 'RUNNING', 'FINISHED', 'SUSPENDED', 'PAUSEBUTTON', 'COUNTDIALOG', 'NPC_SUSPENDED', 'WORLD_SUSPENDED']) exec[(ScriptState as any)[k]] = k;

let P: any, Q: any, N: any, said: string[];
function fixture() {
    for (let i = 0; i < 2048; i++) delete (World.players as any)[i];
    while ((World as any).queue.head()) (World as any).queue.head().unlink();
    const mk = (name: string, slot: number) => {
        const p: any = new Player(name, BigInt(slot), BigInt(slot));
        p.slot = slot;
        p.uid = ((Number(p.username37 & 0x1fffffn) << 11) | slot) >>> 0; // as World.processLogins assigns it
        p.isActive = true;
        (World.players as any)[slot] = p;
        return p;
    };
    P = mk('p', 1);
    Q = mk('q', 2);
    said = [];
    P.messageGame = (m: string) => said.push(m);
    P.wrappedMessageGame = (m: string) => said.push(m);
    const type = NpcType.get(NpcType.getId('rat'));
    N = new Npc(0, 3094, 3107, 1, 1, EntityLifeCycle.RESPAWN, 1, type.id, MoveRestrict.NORMAL, BlockWalk.NPC);
    N.isActive = true;
}
// a state: execution; the pointers P (protected, primary) and Q (protected,
// secondary); player.protect of P and Q; the protected / unprotected probe
// varp of P and of Q; the first message P was sent
function obs(st: any): string {
    return `${exec[st.execution]} ptr ${st.pointerGet(2) ? 'P' : '-'}${st.pointerGet(3) ? 'Q' : '-'} protect ${P.protect ? 'P' : '-'}${Q.protect ? 'Q' : '-'} varp ${P.vars[PROT]}/${P.vars[FREE]} ${Q.vars[PROT]}/${Q.vars[FREE]} told ${JSON.stringify(said[0] ?? '')}`;
}
// the three ways a suspended script comes back
function resume(st: any) {
    said = [];
    if (st.execution === ScriptState.WORLD_SUSPENDED) {
        // the world queue, which goes by the tick
        for (let i = 0; i < 3 && st.execution === ScriptState.WORLD_SUSPENDED; i++) {
            (World as any).currentTick++;
            (World as any).processWorld();
        }
    } else if (st.execution === ScriptState.NPC_SUSPENDED) {
        N.delayed = false; // Npc.turn, the same two lines
        if (!N.delayed && N.activeScript && N.activeScript.execution === ScriptState.NPC_SUSPENDED) N.executeScript(N.activeScript);
    } else {
        const holder = P.activeScript === st ? P : Q; // the player the script was parked on
        holder.delayed = false; // World.processPlayers, the same two lines
        if (!holder.delayed && holder.activeScript && holder.activeScript.execution === ScriptState.SUSPENDED) holder.executeScript(holder.activeScript, true, true);
    }
}
// run: who starts the script — "protected" / "unprotected" (the player P, with
// the npc as its target) or "npc" (the npc N, with P as its target).
// block: the player who has a main modal open when the script is resumed
// (canAccess() is false), or "-".
function run(label: string, who: 'protected' | 'unprotected' | 'npc', block: 'P' | 'Q' | '-', code: Ins[]) {
    fixture();
    const sym = { PROT, FREE, INV, PROT2: PROT + SECOND, UIDP: P.uid, UIDQ: Q.uid };
    const sf = script('[proc,lift]', code, sym);
    const quiet = console.error;
    console.error = () => {};
    let st: any;
    if (who === 'npc') {
        st = ScriptRunner.init(sf, N, P);
        N.executeScript(st);
    } else {
        st = ScriptRunner.init(sf, P, N);
        P.executeScript(st, who === 'protected');
    }
    const first = obs(st);
    let second = '-';
    if (st.execution !== ScriptState.FINISHED && st.execution !== ScriptState.ABORTED) {
        if (block !== '-') (block === 'P' ? P : Q).modalState = 1;
        resume(st);
        second = obs(st);
    }
    console.error = quiet;
    const text = code.map(([op, operand]) => (operand === undefined ? op : op + ' ' + operand)).join('; ');
    console.log([label, who, block, text, first, second].join(' | '));
}

console.log(`# Written by tools/serverdiff/ts/lift/protect.ts, RUN on the reference. Columns:`);
console.log(`# case | who runs the script | who cannot be accessed at the resume | the script | after the first run | after the resume`);
console.log(`# PROT = a protected int varp (${VarPlayerType.get(PROT).debugname}), FREE = an unprotected one (${VarPlayerType.get(FREE).debugname}), PROT2 = PROT of the secondary player,`);
console.log(`# INV = a protected inventory (${InvType.get(INV).debugname}), UIDP / UIDQ = the uid of player P / Q; an operand of 1 on a command is its dot form.`);

const RET: Ins = ['RETURN'];
const set = (v: string): Ins[] => [['PUSH_CONSTANT_INT', 7], ['POP_VARP', v]];
const wait = (op: string): Ins[] => [['PUSH_CONSTANT_INT', 1], [op]];

// control
run('no suspension, protected varp', 'protected', '-', [...set('PROT'), RET]);
run('no suspension, unprotected run, protected varp', 'unprotected', '-', [...set('PROT'), RET]);

// (a) world_delay, then a protected varp, a protected inv, a protected command
run('world_delay, protected varp', 'protected', '-', [...wait('WORLD_DELAY'), ...set('PROT'), RET]);
run('world_delay, unprotected varp', 'protected', '-', [...wait('WORLD_DELAY'), ...set('FREE'), RET]);
run('world_delay, protected inv', 'protected', '-', [...wait('WORLD_DELAY'), ['PUSH_CONSTANT_INT', 'INV'], ['INV_CLEAR'], ...set('FREE'), RET]);
run('world_delay, protected command', 'protected', '-', [...wait('WORLD_DELAY'), ['P_STOPACTION'], ...set('FREE'), RET]);

// (b) npc_delay, then a protected command, a protected varp
run('npc_delay, protected command', 'protected', '-', [...wait('NPC_DELAY'), ['P_STOPACTION'], ...set('FREE'), RET]);
run('npc_delay, protected varp', 'protected', '-', [...wait('NPC_DELAY'), ...set('PROT'), RET]);

// (c) p_delay: the primary slot, and the secondary slot protected by .p_finduid
run('p_delay, protected varp', 'protected', '-', [...wait('P_DELAY'), ...set('PROT'), RET]);
run('p_delay, protected command', 'protected', '-', [...wait('P_DELAY'), ['P_STOPACTION'], ...set('FREE'), RET]);
const dotFind: Ins[] = [['PUSH_CONSTANT_INT', 'UIDQ'], ['P_FINDUID', 1], ['POP_INT_DISCARD']];
run('.p_finduid, no suspension, secondary protected varp', 'protected', '-', [...dotFind, ...set('PROT2'), RET]);
run('.p_finduid, p_delay, secondary protected varp', 'protected', '-', [...dotFind, ...wait('P_DELAY'), ...set('PROT2'), RET]);
run('.p_finduid, p_delay, secondary protected command', 'protected', '-', [...dotFind, ...wait('P_DELAY'), ['P_STOPACTION', 1], ...set('FREE'), RET]);
run('.p_finduid, p_delay, primary protected varp', 'protected', '-', [...dotFind, ...wait('P_DELAY'), ...set('PROT'), RET]);
run('.p_finduid, world_delay, secondary protected varp', 'protected', '-', [...dotFind, ...wait('WORLD_DELAY'), ...set('PROT2'), RET]);
run('.p_finduid, npc_delay, secondary protected varp', 'protected', '-', [...dotFind, ...wait('NPC_DELAY'), ...set('PROT2'), RET]);

// an unprotected run that takes its own player with p_finduid
const find: Ins[] = [['PUSH_CONSTANT_INT', 'UIDP'], ['P_FINDUID'], ['POP_INT_DISCARD']];
run('unprotected run: p_finduid, protected varp', 'unprotected', '-', [...find, ...set('PROT'), RET]);
run('unprotected run: p_finduid, p_delay, protected varp', 'unprotected', '-', [...find, ...wait('P_DELAY'), ...set('PROT'), RET]);
run('unprotected run: p_finduid, world_delay, protected varp', 'unprotected', '-', [...find, ...wait('WORLD_DELAY'), ...set('PROT'), RET]);

// an npc's script: p_finduid, then each suspension, then a protected varp, a protected command
run('npc runs: p_finduid, p_delay, protected varp', 'npc', '-', [...find, ...wait('P_DELAY'), ...set('PROT'), RET]);
run('npc runs: p_finduid, p_delay, protected command', 'npc', '-', [...find, ...wait('P_DELAY'), ['P_STOPACTION'], ...set('FREE'), RET]);
run('npc runs: p_finduid, world_delay, protected varp', 'npc', '-', [...find, ...wait('WORLD_DELAY'), ...set('PROT'), RET]);
run('npc runs: p_finduid, world_delay, protected command', 'npc', '-', [...find, ...wait('WORLD_DELAY'), ['P_STOPACTION'], ...set('FREE'), RET]);
run('npc runs: p_finduid, npc_delay, protected varp', 'npc', '-', [...find, ...wait('NPC_DELAY'), ...set('PROT'), RET]);
// ... and whose error it is when the player's resume of an npc's script throws (there is no secondary player)
run('npc runs: p_finduid, p_delay, a varp of a secondary player there is none of', 'npc', '-', [...find, ...wait('P_DELAY'), ...set('PROT2'), RET]);

// (d) p_finduid after each kind of resume: of the script's own player and of
// another, who can be accessed or cannot. The answer plus 5 is written to the
// unprotected varp of whoever the active player then is: 6 found, 5 not.
for (const op of ['P_DELAY', 'WORLD_DELAY', 'NPC_DELAY']) {
    for (const [who, uid, blocked] of [['same', 'UIDP', 'P'], ['other', 'UIDQ', 'Q']] as const) {
        for (const block of ['-', blocked] as const) {
            run(`${op.toLowerCase()}, p_finduid of the ${who} player${block === '-' ? '' : ', who cannot be accessed'}`, 'protected', block, [...wait(op), ['PUSH_CONSTANT_INT', uid], ['P_FINDUID'], ['PUSH_CONSTANT_INT', 5], ['ADD'], ['POP_VARP', 'FREE'], RET]);
        }
    }
}
// ... and then a protected varp of the player found
run('world_delay, p_finduid of the same player, protected varp', 'protected', '-', [...wait('WORLD_DELAY'), ...find, ...set('PROT'), RET]);
run('npc_delay, p_finduid of the same player, protected varp', 'protected', '-', [...wait('NPC_DELAY'), ...find, ...set('PROT'), RET]);
process.exit(0);
