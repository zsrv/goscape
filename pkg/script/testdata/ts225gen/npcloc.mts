// NpcOps and LocOps: the commands that address active_npc / active_loc.
import NpcOps from '#/engine/script/handlers/NpcOps.js';
import LocOps from '#/engine/script/handlers/LocOps.js';
import { Suite, DOC, PREPS, TOK, IGNORE, HOOKS, resetHeader, tok, cfg, World, W, CoordGrid, FIX, uidOf, worldStub, onWorldReset, ScriptOpcode, Npc, EntityLifeCycle } from './harness.mts';
import type { Spec } from './harness.mts';
import * as C from './cfgs.mts';
import { terrain } from './server.mts';

const X = FIX.x;
const Z = FIX.z;
const pack = (level: number, x: number, z: number) => CoordGrid.packCoord(level, x, z);

function common() {
    resetHeader();
    HOOKS.after.length = 0;
    for (const name of ['getPlayerByUid', 'getNpc', 'getTotalPlayers', 'getPlayerByHash64', 'getNextNid', 'getLoc']) IGNORE.W.add(name);
    for (const name of ['heroPoints.findHero', 'targetWithinMaxRange', 'hasWaypoints']) IGNORE.N.add(name);
    // the world is asked, not changed: these four would add to / remove from zones
    for (const name of ['addNpc', 'removeNpc', 'addLoc', 'removeLoc', 'changeLoc', 'animLoc', 'mergeLoc']) worldStub[name] = () => {};
    onWorldReset(() => terrain(false));
    PREPS.terrain = () => terrain(true);
    PREPS.tick = (_fx, arg) => {
        World.currentTick = Number(arg);
    };
    // the bound entities take their places in the world: slots, lists, zones
    PREPS.world = fx => {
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
    tok('C', pack(0, X + 3, Z + 4));
    tok('C1', pack(1, X, Z));
    tok('CE', pack(0, X + 10, Z + 5));
    tok('CN1', pack(0, X + 1, Z + 1)); // where the first npc stands
    tok('CL1', pack(0, X + 1, Z + 2)); // where the first loc stands
    tok('CP', pack(0, X, Z));
    tok('CFAR', pack(0, X + 100, Z + 100));
}

export function npcOps(dir: string) {
    common();
    const npcs = C.all<any>(C.NpcType);
    const npcT = npcs.find(n => n.op && n.op[0] && !n.op[1] && n.size === 1 && n.category !== -1 && n.params && n.params.size > 0 && n.respawnrate !== 100)
        // REVISION-SPECIFIC (e1dea19f): no npc of the 225 content has op1 without op2 and params; take one with both ops.
        ?? npcs.find(n => n.op && n.op[0] && n.size === 1 && n.category !== -1 && n.params && n.params.size > 0 && n.respawnrate !== 100);
    FIX.npcType = npcT.id;
    C.npc('FIXNPC', npcT);
    const other = C.npc('NPC2', npcs.find(n => n.id !== npcT.id && n.size === 1 && n.category !== npcT.category && n.category !== -1));
    tok('NPCCOUNT', C.NpcType.count);
    tok('NUID1', (npcT.id << 16) | 1);
    tok('NUID2', (npcT.id << 16) | 2);
    tok('NUIDTYPE', (other.id << 16) | 1);
    tok('NUIDX', (npcT.id << 16) | 99);
    C.category('CAT', npcT.category);
    C.category('CAT2', other.category);
    tok('CATCOUNT', C.CategoryType.count);
    C.seq('SEQ', C.all<any>(C.SeqType)[7]);
    C.spotanim('SPOT', C.all<any>(C.SpotanimType)[3]);
    tok('SPOTCOUNT', C.SpotanimType.count);
    const params = C.all<any>(C.ParamType);
    const has = (id: number) => npcT.params.has(id);
    const PARAMS: string[] = [];
    const put = (name: string, p: any) => {
        if (p) {
            C.param(name, p);
            PARAMS.push(name);
        }
    };
    put('PINT', params.find(p => !p.isString() && has(p.id)));
    put('PSTR', params.find(p => p.isString() && has(p.id)));
    put('PINTDEF', params.find(p => !p.isString() && !has(p.id)));
    put('PSTRDEF', params.find(p => p.isString() && !has(p.id) && p.defaultString !== null));
    tok('PARAMCOUNT', C.ParamType.count);
    PARAMS.push('X', 'N', 'PARAMCOUNT');
    C.hunt('HUNT0', C.all<any>(C.HuntType)[0]);
    C.hunt('HUNT', C.all<any>(C.HuntType)[1]);
    tok('HUNTCOUNT', C.HuntType.count);
    tok('UID1', uidOf(1));
    // what a freshly constructed npc of the fixture type answers
    const fresh: any = new Npc(0, X + 1, Z + 1, 1, 1, EntityLifeCycle.RESPAWN, 1, npcT.id, 0 as any);
    cfg('npcdefaults', { levels: Array.from(fresh.levels), baseLevels: Array.from(fresh.baseLevels), targetOp: fresh.targetOp, lastMovement: fresh.lastMovement });

    PREPS.lastmove = (fx, arg) => {
        for (const n of [fx.N1, fx.N2]) if (n) n.lastMovement = Number(arg);
    };
    // the bound npcs are of the named type (the two appended npcs: no name, and the empty name)
    C.npc('NPCNONAME', npcs.find(n => n.name === null));
    C.npc('NPCEMPTYNAME', npcs.find(n => n.name === ''));
    PREPS.npctype = (fx, arg) => {
        for (const n of [fx.N1, fx.N2]) if (n) n.type = TOK[arg];
    };
    // stats=<base>:<current> for every stat of every bound npc
    PREPS.stats = (fx, arg) => {
        const [base, cur] = arg.split(':').map(Number);
        for (const n of [fx.N1, fx.N2]) {
            if (n) {
                n.baseLevels.fill(base);
                n.levels.fill(cur);
            }
        }
    };
    PREPS.hero = fx => {
        for (const n of [fx.N1, fx.N2]) if (n) n.heroPoints.addHero(1n, 10);
    };
    PREPS.heronobody = fx => {
        for (const n of [fx.N1, fx.N2]) if (n) n.heroPoints.addHero(77n, 10);
    };
    PREPS.mode = (fx, arg) => {
        for (const n of [fx.N1, fx.N2]) if (n) n.targetOp = Number(arg);
    };
    PREPS.waypoint = fx => {
        for (const n of [fx.N1, fx.N2]) {
            if (n) {
                n.waypoints[0] = pack(0, X + 7, Z + 7);
                n.waypointIndex = 0;
            }
        }
    };
    // NPC_FINDALLZONE has run on the zone of the fixture; findnext: and NPC_FINDNEXT once
    PREPS.zoned = fx => {
        fx.state.pushInt(pack(0, X, Z));
        NpcOps[ScriptOpcode.NPC_FINDALLZONE](fx.state);
    };
    // NPC_FINDALLANY / NPC_HUNTALL have run from the fixture's tile with distance 5, no visibility test
    PREPS.foundall = fx => {
        for (const v of [pack(0, X, Z), 5, 0]) fx.state.pushInt(v);
        NpcOps[ScriptOpcode.NPC_FINDALLANY](fx.state);
    };
    PREPS.huntedall = fx => {
        for (const v of [pack(0, X, Z), 5, 0]) fx.state.pushInt(v);
        NpcOps[ScriptOpcode.NPC_HUNTALL](fx.state);
    };
    PREPS.npcsfull = () => {
        W.npcs.ids.fill(0);
    };
    PREPS.findnext = fx => {
        const op = fx.state.script.intOperands[0];
        fx.state.script.intOperands[0] = 0;
        NpcOps[ScriptOpcode.NPC_FINDNEXT](fx.state);
        fx.state.isp = 0;
        fx.state.script.intOperands[0] = op;
    };

    const s = new Suite(NpcOps, 'NpcOps');
    // the command and its `.` form against no npc, the npc, the other npc, both
    const STD = ['-', 'n', 'm', 'nm'];
    const N = (op: string, base: string, spec: Partial<Spec> = {}) => s.add(op, base, { operands: [0, 1], setups: STD, ...spec });

    N('NPC_FINDUID', 'NUID1', { noalts: true, extra: ['NUID2', 'NUIDTYPE', 'NUIDX', 'N', '0'], prep: [['world'], []] });
    N('NPC_ADD', 'C,FIXNPC,100', { noalts: true, extra: ['N,FIXNPC,100', 'C,X,100', 'C,N,100', 'C,NPCCOUNT,100', 'C,FIXNPC,0', 'C,FIXNPC,N', 'N,X,0', 'C,X,0', 'C1,NPC2,1'], setups: ['-', 'n', 'nm'] });
    N('NPC_ANIM', 'SEQ,0', { noalts: true, extra: ['SEQ,N', 'X,0', 'N,0', 'N,N', 'SEQ,5'] });
    for (const op of ['NPC_BASESTAT', 'NPC_STAT']) N(op, '3', { noalts: true, extra: ['0', '5', '6', 'N', '-2'], prep: [['stats=60:50']] });
    for (const op of ['NPC_CATEGORY', 'NPC_COORD', 'NPC_DEL', 'NPC_TYPE', 'NPC_NAME', 'NPC_UID', 'NPC_ATTACKRANGE', 'NPC_INRANGE']) N(op, '');
    N('NPC_NAME', '', { setups: ['n', 'nm'], prep: [['npctype=NPCNONAME'], ['npctype=NPCEMPTYNAME']] });
    N('NPC_GETMODE', '', { prep: [[], ['mode=5']] });
    N('NPC_DESTINATION', '', { prep: [[], ['waypoint']] });
    N('NPC_FINDHERO', '', { setups: ['-', 'n', 'np', 'nq', 'm', 'nmpq'], prep: [[], ['world', 'hero'], ['world', 'heronobody'], ['hero']] });
    N('NPC_ARRIVEDELAY', '', { prep: [[], ['lastmove=98'], ['lastmove=99'], ['lastmove=100'], ['lastmove=101']] });
    N('NPC_DELAY', '3', { noalts: true, extra: ['0', 'N', '-2'] });
    for (const op of ['NPC_FACESQUARE', 'NPC_TELE', 'NPC_WALK', 'NPC_RANGE']) N(op, 'C', { noalts: true, extra: ['N', 'C1', 'CN1', 'CFAR', '0'] });
    N('NPC_PARAM', PARAMS[0], { noalts: true, extra: PARAMS });
    N('NPC_QUEUE', '1,7,5', { noalts: true, extra: ['0,7,5', '19,7,5', '20,7,5', 'N,7,5', '1,N,5', '1,7,N', '1,7,0', '20,7,N', 'N,N,N'] });
    N('NPC_SAY', '', { strs: ['hello'], strAlts: [['']] });
    N('NPC_SETHUNT', '5', { noalts: true, extra: ['0', 'N'] });
    N('NPC_SETHUNTMODE', 'HUNT', { noalts: true, extra: ['N', 'X', 'HUNTCOUNT', '0'] });
    N('NPC_SETTIMER', '5', { noalts: true, extra: ['0', 'N'] });
    const SA = ['3,5,0', '3,0,10', '3,5,10', '0,5,0', '5,5,0', '6,5,0', 'N,5,0', '3,N,0', '3,5,N', '3,300,0', '3,-5,0', '3,-100,0', 'N,N,N', '6,N,N'];
    for (const op of ['NPC_STATHEAL', 'NPC_STATADD', 'NPC_STATSUB']) N(op, SA[0], { noalts: true, extra: SA, prep: [['stats=60:50'], ['stats=60:60'], ['stats=60:70'], ['stats=1:0']] });
    N('NPC_DAMAGE', '1,5', { noalts: true, extra: ['0,5', '2,5', '3,5', 'N,5', '1,N', '1,0', 'N,N', '3,N'] });
    N('SPOTANIM_NPC', 'SPOT,50,0', { noalts: true, extra: ['SPOT,50,N', 'SPOT,N,0', 'X,50,0', 'N,50,0', 'SPOTCOUNT,50,0', 'X,N,N', 'X,N,0', 'X,50,N'] });
    for (const op of ['NPC_CHANGETYPE', 'NPC_CHANGETYPE_KEEPALL']) N(op, 'NPC2,100', { noalts: true, extra: ['X,100', 'N,100', 'NPCCOUNT,100', 'NPC2,0', 'NPC2,N', 'X,0', 'FIXNPC,1'] });
    N('NPC_HEROPOINTS', '5', { noalts: true, extra: ['0', 'N'], setups: ['-', 'n', 'p', 'np', 'nq', 'm', 'mq', 'mp', 'nmpq'] });
    N('NPC_WALKTRIGGER', '1,7', { noalts: true, extra: ['0,7', '19,7', '20,7', 'N,7', '1,N'] });
    N('NPC_HASOP', '1', { noalts: true, extra: ['2', '5', '0', 'N', '6', '-2'] });
    // every mode, against every kind of target bound and not
    const modes: string[] = [];
    for (let m = -1; m <= 67; m++) modes.push(String(m));
    N('NPC_SETMODE', '1', { noalts: true, extra: [...modes, '-2', '68', '100'], setups: ['-', 'n', 'm', 'nm', 'np', 'npq', 'nl', 'nk', 'no', 'nj', 'nmplo', 'mq', 'mp'] });

    const V = ['0', '1', '2', '3', 'N'];
    const find4 = (second: string[]) => {
        const out: string[] = [];
        for (const t of second) out.push(`CP,${t},5,0`);
        for (const v of V) out.push(`CP,${second[0]},5,${v}`);
        out.push(`N,${second[0]},5,0`, `CP,${second[0]},N,0`, `CP,${second[0]},0,0`, `CFAR,${second[0]},5,0`, `C1,${second[0]},5,0`, `N,X,N,3`, `CP,X,N,3`, `CP,${second[0]},N,3`);
        return out;
    };
    const W2 = [['world'], []];
    N('NPC_FIND', 'CP,FIXNPC,5,0', { noalts: true, extra: find4(['FIXNPC', 'NPC2', 'X', 'N', 'NPCCOUNT']), setups: ['-', 'n'], prep: W2 });
    N('NPC_FINDCAT', 'CP,CAT,5,0', { noalts: true, extra: find4(['CAT', 'CAT2', 'X', 'N', 'CATCOUNT']), setups: ['-', 'n'], prep: W2 });
    N('NPC_FINDALL', 'CP,FIXNPC,5,0', { noalts: true, extra: find4(['FIXNPC', 'NPC2', 'X', 'N', 'NPCCOUNT']), setups: ['-', 'n'], prep: W2 });
    const find3: string[] = [];
    for (const v of V) find3.push(`CP,5,${v}`);
    find3.push('N,5,0', 'CP,N,0', 'CP,0,0', 'CFAR,5,0', 'C1,5,0', 'N,N,3', 'CP,N,3');
    for (const op of ['NPC_HUNT', 'NPC_HUNTALL', 'NPC_FINDALLANY']) N(op, 'CP,5,0', { noalts: true, extra: find3, setups: ['-', 'n'], prep: W2 });
    N('NPC_FINDEXACT', 'CN1,FIXNPC', { noalts: true, extra: ['CN1,NPC2', 'CP,FIXNPC', 'CN1,X', 'CN1,N', 'N,FIXNPC', 'N,X', 'C1,FIXNPC'], setups: ['-', 'n'], prep: W2 });
    N('NPC_FINDALLZONE', 'CP', { noalts: true, extra: ['N', 'CFAR', 'C1'], setups: ['-', 'n'] });
    N('NPC_FINDNEXT', '', { setups: ['-', 'n', 'nm'], prep: [[], ['world', 'zoned'], ['world', 'zoned', 'findnext'], ['world', 'zoned', 'findnext', 'findnext'], ['zoned'], ['world', 'zoned', 'tick=101']] });
    // the iterator of an earlier tick: of NPC_FINDALLANY (the distance scan,
    // ScriptIterators.ts:343) and of NPC_HUNTALL (NpcHuntAllCommandIterator, :272)
    N('NPC_FINDNEXT', '', { operands: [0], setups: ['n'], prep: [['world', 'foundall', 'tick=101'], ['world', 'huntedall', 'tick=101'], ['world', 'foundall'], ['world', 'huntedall']] });
    // every npc id is taken: World.getNextNid() throws (EntityList.ts:33)
    N('NPC_ADD', 'CP,FIXNPC,100', { operands: [0], noalts: true, setups: ['-'], prep: [['npcsfull']] });
    // an operand past the pointer list of checkedHandler: `1 << undefined` asks for ActivePlayer
    N('NPC_COORD', '', { operands: [2], setups: ['-', 'n', 'm', 'p', 'pn', 'pm'] });

    s.write(dir, 'ts225_npcops_vectors.txt', [
        ...DOC,
        '',
        'NpcOps.ts. The first npc stands at (3201, 3201, 0) with nid 1, the second',
        'one tile east with nid 2; the players at (3200, 3200) and one tile east.',
        'World.currentTick is 100. World.addNpc / removeNpc are stubbed: the request',
        'is recorded, the world is not changed. Preps act on every bound npc:',
        '  world         the bound entities are in the npc list, the player list and',
        '                their zones',
        '  stats=<base>:<current>   lastmove=N   mode=N (targetOp)',
        '  waypoint      a route is queued whose destination is (3207, 3207)',
        '  hero          the first player is the top damage dealer; heronobody: a',
        '                player who is gone',
        '  zoned         NPC_FINDALLZONE has run on the fixture\'s zone',
        '  findnext      and NPC_FINDNEXT once more',
        '  foundall      NPC_FINDALLANY has run from the fixture\'s tile, distance 5',
        '  huntedall     NPC_HUNTALL has run from the fixture\'s tile, distance 5',
        '  npcsfull      every npc id is taken (World.getNextNid() throws)',
        '  tick=N        the world is at tick N (after the other preps)'
    ]);
}

export function locOps(dir: string) {
    common();
    const locs = C.all<any>(C.LocType);
    const locT = locs.find(l => l.op && l.op[0] && l.width === 1 && l.length === 1 && l.category !== -1 && l.name && l.params && l.params.size > 0);
    FIX.locType = locT.id;
    C.loc('FIXLOC', locT);
    const big = C.loc('LOCBIG', locs.find(l => l.width === 2 && l.length === 3));
    void big;
    C.loc('LOC2', locs.find(l => l.id !== locT.id && l.width === 1 && l.length === 1 && !l.name));
    tok('LOCCOUNT', C.LocType.count);
    C.seq('SEQ', C.all<any>(C.SeqType)[7]);
    tok('SEQCOUNT', C.SeqType.count);
    const params = C.all<any>(C.ParamType);
    const has = (id: number) => locT.params.has(id);
    const PARAMS: string[] = [];
    const put = (name: string, p: any) => {
        if (p) {
            C.param(name, p);
            PARAMS.push(name);
        }
    };
    put('PINT', params.find(p => !p.isString() && has(p.id)));
    put('PSTR', params.find(p => p.isString() && has(p.id)));
    put('PINTDEF', params.find(p => !p.isString() && !has(p.id)));
    put('PSTRDEF', params.find(p => p.isString() && !has(p.id) && p.defaultString !== null));
    tok('PARAMCOUNT', C.ParamType.count);
    PARAMS.push('X', 'N', 'PARAMCOUNT');

    PREPS.zoned = fx => {
        fx.state.pushInt(pack(0, X, Z));
        LocOps[ScriptOpcode.LOC_FINDALLZONE](fx.state);
    };
    PREPS.findnext = fx => {
        const op = fx.state.script.intOperands[0];
        fx.state.script.intOperands[0] = 0;
        LocOps[ScriptOpcode.LOC_FINDNEXT](fx.state);
        fx.state.isp = 0;
        fx.state.script.intOperands[0] = op;
    };

    const s = new Suite(LocOps, 'LocOps');
    const STD = ['-', 'l', 'k', 'lk'];
    const L = (op: string, base: string, spec: Partial<Spec> = {}) => s.add(op, base, { operands: [0, 1], setups: STD, ...spec });

    // LOC_ADD: a free tile (a loc is created) and the tile of the bound loc (it is changed: the
    // fixture loc is a centrepiece, shape 10, so any shape of that layer changes it)
    const add: string[] = [];
    for (const c of ['C', 'CL1']) for (const sh of ['10', '0', '22', '4', '11', '9']) add.push(`${c},LOC2,0,${sh},100`);
    add.push('N,LOC2,0,10,100', 'C,X,0,10,100', 'C,N,0,10,100', 'C,LOCCOUNT,0,10,100', 'C,LOC2,4,10,100', 'C,LOC2,N,10,100', 'C,LOC2,3,10,100', 'C,LOC2,0,23,100', 'C,LOC2,0,N,100', 'C,LOC2,0,10,0', 'C,LOC2,0,10,N', 'N,X,4,23,0', 'C,X,4,23,0', 'C,LOC2,4,23,0', 'C,LOC2,0,23,0', 'C,LOCBIG,1,10,5', 'C1,LOC2,2,10,1');
    L('LOC_ADD', add[0], { noalts: true, extra: add, setups: ['-', 'l', 'lk'], prep: [['world'], []] });
    for (const op of ['LOC_ANGLE', 'LOC_CATEGORY', 'LOC_COORD', 'LOC_TYPE', 'LOC_NAME', 'LOC_SHAPE']) L(op, '');
    L('LOC_ANIM', 'SEQ', { noalts: true, extra: ['X', 'N', 'SEQCOUNT'] });
    L('LOC_CHANGE', 'LOC2,100', { noalts: true, extra: ['X,100', 'N,100', 'LOCCOUNT,100', 'LOC2,0', 'LOC2,N', 'X,0', 'X,N'] });
    L('LOC_DEL', '100', { noalts: true, extra: ['1', '0', 'N'] });
    L('LOC_FIND', 'CL1,FIXLOC', { noalts: true, extra: ['CL1,LOC2', 'C,FIXLOC', 'CL1,X', 'CL1,N', 'N,FIXLOC', 'N,X', 'C1,FIXLOC'], setups: ['-', 'l', 'lk'], prep: [['world'], []] });
    L('LOC_FINDALLZONE', 'CP', { noalts: true, extra: ['N', 'CFAR', 'C1'], setups: ['-', 'l'] });
    L('LOC_FINDNEXT', '', { setups: ['-', 'l', 'lk'], prep: [[], ['world', 'zoned'], ['world', 'zoned', 'findnext'], ['world', 'zoned', 'findnext', 'findnext'], ['zoned'], ['world', 'zoned', 'tick=101']] });
    // an operand past the pointer list of checkedHandler: `1 << undefined` asks for ActivePlayer
    L('LOC_COORD', '', { operands: [2], setups: ['-', 'l', 'k', 'p', 'pl', 'pk'] });
    L('LOC_PARAM', PARAMS[0], { noalts: true, extra: PARAMS });

    s.write(dir, 'ts225_locops_vectors.txt', [
        ...DOC,
        '',
        'LocOps.ts. The first loc stands at (3201, 3202, 0), a centrepiece (shape',
        '10) facing west (angle 0); the second one tile east. World.addLoc /',
        'changeLoc / removeLoc / animLoc are stubbed: the request is recorded, the',
        'world is not changed. prep world puts the bound locs into their zone;',
        'zoned: LOC_FINDALLZONE has run on that zone; findnext: and LOC_FINDNEXT',
        'once more; tick=N: the world is at tick N (after the other preps).'
    ]);
}
