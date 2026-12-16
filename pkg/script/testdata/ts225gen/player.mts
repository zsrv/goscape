// PlayerOps: every command that addresses active_player.
import PlayerOps from '#/engine/script/handlers/PlayerOps.js';
import ServerTriggerType from '#/engine/script/ServerTriggerType.js';
import Component from '#/cache/config/Component.js';
import JavaRandom from '#/util/JavaRandom.js';
import { Suite, DOC, PREPS, IGNORE, HOOKS, resetHeader, tok, cfg, World, W, CoordGrid, FIX, uidOf, ScriptProvider, ScriptOpcode, mkPlayer, Environment, onWorldReset } from './harness.mts';
import type { Spec } from './harness.mts';
import * as C from './cfgs.mts';
import { registerScripts, SCRIPTS } from './core.mts';
import { terrain } from './server.mts';

const X = FIX.x;
const Z = FIX.z;

export function playerOps(dir: string) {
    resetHeader();
    registerScripts();
    (JavaRandom as any).nextDouble = () => 0.5;
    for (const name of ['getPlayerByUid', 'getNpc', 'getTotalPlayers', 'getPlayerByHash64']) IGNORE.W.add(name);
    for (const name of ['canAccess', 'busy', 'hasInteraction', 'hasWaypoints', 'inOperableDistance', 'timers.values', 'queue.all', 'weakQueue.all', 'heroPoints.findHero']) IGNORE.P.add(name);

    // the bound npc / loc / obj have an op in slot 1 and none in slot 2
    const hasOps = (t: any) => t.op && t.op[0] && !t.op[1];
    const npcT = C.all<any>(C.NpcType).find(n => hasOps(n) && n.size === 1);
    const locT = C.all<any>(C.LocType).find(l => hasOps(l) && l.width === 1 && l.length === 1);
    const objT = C.all<any>(C.ObjType).find(o => o.op && o.op[2] && !o.op[0]);
    FIX.npcType = npcT.id;
    FIX.locType = locT.id;
    FIX.objType = objT.id;
    C.npc('FIXNPC', npcT);
    C.loc('FIXLOC', locT);
    C.obj('FIXOBJ', objT);

    const pack = (level: number, x: number, z: number) => CoordGrid.packCoord(level, x, z);
    tok('C', pack(0, X + 3, Z + 4));
    tok('C1', pack(1, X, Z));
    tok('CE', pack(0, X + 10, Z + 5));
    tok('UID1', uidOf(1));
    tok('UID2', uidOf(2));
    tok('UIDX', uidOf(9));
    tok('NPCCOUNT', C.NpcType.count);
    tok('OBJCOUNT', C.ObjType.count);
    C.seq('SEQ', C.all<any>(C.SeqType)[7]);
    tok('SEQCOUNT', C.SeqType.count);
    C.spotanim('SPOT', C.all<any>(C.SpotanimType)[3]);
    const invs = C.all<any>(C.InvType);
    C.inv('INV', invs.find(i => i.debugname === 'worn') ?? invs[0]);
    tok('INVCOUNT', C.InvType.count);
    const idks = C.all<any>(C.IdkType);
    const IDKS: string[] = [];
    for (let type = 0; type < 14; type++) {
        const k = idks.find(i => i.type === type);
        if (k) {
            C.idk('IDK' + type, k);
            IDKS.push('IDK' + type);
        }
    }
    tok('IDKCOUNT', C.IdkType.count);
    // a main-modal interface and a few components
    let com = 0;
    for (let i = 20; i < Component.count; i++) {
        const c: any = Component.get(i);
        if (c && c.rootLayer === c.id) {
            com = i;
            break;
        }
    }
    if (com === 0) com = 3000;
    tok('COM', com);
    tok('COM2', com + 1);

    tok('VARPRUN', C.VarPlayerType.RUN);
    // what a player who has just been constructed answers
    const fresh = mkPlayer(1);
    cfg('playerdefaults', {
        lastCom: fresh.lastCom, lastItem: fresh.lastItem, lastSlot: fresh.lastSlot, lastUseItem: fresh.lastUseItem, lastUseSlot: fresh.lastUseSlot,
        lastTargetSlot: fresh.lastTargetSlot, walktrigger: fresh.walktrigger, runenergy: fresh.runenergy, members: fresh.members, runweight: fresh.runweight,
        gender: fresh.gender, staffModLevel: fresh.staffModLevel, headicons: fresh.headicons, lowMemory: fresh.lowMemory, afkEventReady: fresh.afkEventReady,
        levels: Array.from(fresh.levels), baseLevels: Array.from(fresh.baseLevels), lastMovement: fresh.lastMovement, runVarp: C.VarPlayerType.RUN
    });
    const T = ServerTriggerType;
    PREPS.trigger = (fx, arg) => {
        fx.state.trigger = Number(arg);
    };
    PREPS.noaccess = fx => {
        for (const p of [fx.P1, fx.P2]) if (p) p.protect = true;
    };
    PREPS.lowmem = fx => {
        for (const p of [fx.P1, fx.P2]) if (p) p.lowMemory = true;
    };
    PREPS.lastmove = (fx, arg) => {
        for (const p of [fx.P1, fx.P2]) if (p) p.lastMovement = Number(arg);
    };
    PREPS.gender = (fx, arg) => {
        for (const p of [fx.P1, fx.P2]) if (p) p.gender = Number(arg);
    };
    // stats=<base>:<current> for every stat of every bound player
    PREPS.stats = (fx, arg) => {
        const [base, cur] = arg.split(':').map(Number);
        for (const p of [fx.P1, fx.P2]) {
            if (p) {
                p.baseLevels.fill(base);
                p.levels.fill(cur);
            }
        }
    };
    PREPS.energy = (fx, arg) => {
        for (const p of [fx.P1, fx.P2]) if (p) p.runenergy = Number(arg);
    };
    PREPS.afk = fx => {
        for (const p of [fx.P1, fx.P2]) if (p) p.afkEventReady = true;
    };
    PREPS.staff = (fx, arg) => {
        for (const p of [fx.P1, fx.P2]) if (p) p.staffModLevel = Number(arg);
    };
    PREPS.delayed = fx => {
        for (const p of [fx.P1, fx.P2]) if (p) p.delayed = true;
    };
    PREPS.loggingout = fx => {
        for (const p of [fx.P1, fx.P2]) if (p) p.loggingOut = true;
    };
    // the first player has PROC queued twice and weak-queued once, and PROC0 on a timer whose clock reads 7
    PREPS.queued = fx => {
        const proc = ScriptProvider.get(SCRIPTS.PROC.id)!;
        const proc0 = ScriptProvider.get(SCRIPTS.PROC0.id)!;
        for (const p of [fx.P1, fx.P2]) {
            if (!p) continue;
            p.enqueueScript(proc, 0, 5, [1]);
            p.enqueueScript(proc, 0, 5, [2]);
            p.enqueueScript(proc, 3, 5, [3]);
            p.setTimer(0, proc0, [], 20);
            for (const t of p.timers.values()) t.clock = 7;
        }
    };
    // each bound player is the other's (or its own) top damage dealer
    PREPS.hero = fx => {
        for (const p of [fx.P1, fx.P2]) if (p) W.playerLoop.add(BigInt(p.slot), p);
        if (fx.P1) fx.P1.heroPoints.addHero((fx.P2 ?? fx.P1).hash64, 10);
        if (fx.P2) fx.P2.heroPoints.addHero((fx.P1 ?? fx.P2).hash64, 10);
    };
    PREPS.heronobody = fx => {
        if (fx.P1) fx.P1.heroPoints.addHero(77n, 10);
        if (fx.P2) fx.P2.heroPoints.addHero(77n, 10);
    };
    PREPS.world = fx => {
        for (const p of [fx.P1, fx.P2]) if (p) World.gameMap.getZone(p.x, p.z, p.level).enter(p);
    };
    PREPS.terrain = () => terrain(true);
    PREPS.tick = (_fx, arg) => {
        World.currentTick = Number(arg);
    };
    PREPS.nodebug = () => {
        (Environment as any).NODE_DEBUG = false;
    };
    // HUNTALL has already been run from the first player's tile with distance 5, no visibility test
    PREPS.hunted = fx => {
        fx.state.pushInt(pack(0, X, Z));
        fx.state.pushInt(5);
        fx.state.pushInt(0);
        PlayerOps[ScriptOpcode.HUNTALL](fx.state);
    };
    PREPS.huntnext = fx => {
        const op = fx.state.script.intOperands[0];
        fx.state.script.intOperands[0] = 0;
        PlayerOps[ScriptOpcode.HUNTNEXT](fx.state);
        fx.state.isp = 0;
        fx.state.script.intOperands[0] = op;
    };

    // P_WALK asks the route finder; what matters here is where to
    HOOKS.after.length = 0;
    HOOKS.after.push((_fx, out) => {
        // a queued script's or timer's arguments: ints first, then strings — the callee takes
        // them into separate locals, so only the order within each kind exists
        const sortArgs = (list: string) => {
            const args = list === '' ? [] : list.split(',');
            return [...args.filter(a => !a.startsWith('"')), ...args.filter(a => a.startsWith('"'))].join(',');
        };
        for (let i = out.length - 1; i >= 0; i--) {
            out[i] = out[i].replace(/queueWaypoints\(\[[^\]]*\]\)/, 'queueWaypoints(route)');
            out[i] = out[i].replace(/(enqueueScript\(S\d+,\d+,-?\d+,)\[(.*)\]\)$/, (_m, head, list) => `${head}[${sortArgs(list)}])`);
            out[i] = out[i].replace(/(setTimer\(\d+,S\d+,)\[(.*)\](,-?\d+\))$/, (_m, head, list, tail) => `${head}[${sortArgs(list)}]${tail}`);
            // SETGENDER converts the seven body parts through Player.MALE_FEMALE_MAP / FEMALE_MALE_MAP
            // itself; goscape hands the whole conversion to the player. Only the gender is compared.
            if (/^P\d body\[\d\]=/.test(out[i]) && out.some(e => /^P\d gender=/.test(e))) out.splice(i, 1);
        }
    });

    onWorldReset(() => {
        (Environment as any).NODE_DEBUG = true;
    });
    const s = new Suite(PlayerOps, 'PlayerOps');
    // the standard matrix: the command and its `.` form, against no player, a player, a protected
    // player — the right one and the wrong one
    const STD = ['-', 'p', 'pP', 'q', 'qQ', 'pPqQ'];
    const P = (op: string, base: string, spec: Partial<Spec> = {}) => s.add(op, base, { operands: [0, 1], setups: STD, ...spec });
    const withEntity = (letters: string) => ['-', 'p', 'pP', 'pP' + letters, 'p' + letters, letters, 'qQ', 'qQ' + letters, 'pPqQ' + letters];

    P('FINDUID', 'UID1', { noalts: true, extra: ['UID2', 'UIDX', 'N', '0'], setups: ['-', 'p', 'q', 'pq', 'pPqQ'] });
    P('P_FINDUID', 'UID1', { noalts: true, extra: ['UID2', 'UIDX', 'N', '0'], setups: ['-', 'p', 'pP', 'q', 'qQ', 'pq', 'pPq', 'pqQ', 'pPqQ'], prep: [[], ['noaccess'], ['delayed']] });

    const Q = ['PROC,5,7', 'NOSCRIPT,5,7', 'N,5,7', 'PROC,0,7', 'PROC,N,7', 'PROC,5,N', 'PROC0,5,7', 'NOSCRIPT,N,N'];
    // REVISION-SPECIFIC (e1dea19f): STRONGQUEUE takes its arguments as the VARARG commands do
    // (popScriptArgs, then the delay, then the script; PlayerOps.ts:97-108), so it is in that group below.
    for (const op of ['QUEUE', 'WEAKQUEUE']) P(op, Q[0], { noalts: true, extra: Q });
    P('LONGQUEUE', 'PROC,5,7,1', { noalts: true, extra: ['NOSCRIPT,5,7,1', 'N,5,7,1', 'PROC,0,7,0', 'PROC,N,N,N', 'PROC,5,7,2'] });
    for (const op of ['QUEUEVARARG', 'WEAKQUEUEVARARG', 'STRONGQUEUEVARARG', 'STRONGQUEUE']) {
        P(op, 'PROC,5,11,22', { noalts: true, extra: ['NOSCRIPT,5,11,22', 'PROC,N,11,22'], strs: ['a', 'iis'], strAlts: [['a', 'isi'], ['a', 'ii']] });
        P(op, 'PROC,5', { noalts: true, extra: ['NOSCRIPT,5'], strs: [''], strAlts: [['x', 'y', 'ss']] });
    }
    P('LONGQUEUEVARARG', 'PROC,5,1,11,22', { noalts: true, extra: ['NOSCRIPT,5,1,11,22', 'PROC,N,0,11,22'], strs: ['a', 'iis'], strAlts: [['a', 'ii']] });
    P('LONGQUEUEVARARG', 'PROC,5,1', { noalts: true, strs: [''] });
    for (const op of ['SETTIMER', 'SOFTTIMER']) {
        P(op, 'PROC,10,11,22', { noalts: true, extra: ['NOSCRIPT,10,11,22', 'N,10,11,22', 'PROC,N,11,22', 'PROC,0,11,22'], strs: ['a', 'iis'], strAlts: [['a', 'ii']] });
        P(op, 'PROC,10', { noalts: true, extra: ['NOSCRIPT,10'], strs: [''] });
    }
    for (const op of ['CLEARTIMER', 'CLEARSOFTTIMER', 'CLEARQUEUE', 'WALKTRIGGER']) P(op, 'PROC', { noalts: true, extra: ['NOSCRIPT', 'N', 'PROC0'] });
    P('GETTIMER', 'PROC0', { noalts: true, extra: ['PROC', 'NOSCRIPT', 'N'], prep: [[], ['queued']] });
    P('GETQUEUE', 'PROC', { noalts: true, extra: ['PROC0', 'NOSCRIPT', 'N'], prep: [[], ['queued']] });
    P('GETWALKTRIGGER', '');

    P('ANIM', 'SEQ,0', { extra: ['X,0', 'SEQCOUNT,0', 'SEQ,5'] });
    P('BUILDAPPEARANCE', 'INV', { noalts: true, extra: ['X', 'N', 'INVCOUNT'] });
    for (const op of ['CAM_LOOKAT', 'CAM_MOVETO']) P(op, 'C,100,5,6', { noalts: true, extra: ['N,100,5,6', 'C1,0,0,0', 'C,N,N,N'] });
    P('CAM_SHAKE', '1,2,3,4', { noalts: true, extra: ['N,N,N,N', '0,0,0,0'] });
    for (const op of ['CAM_RESET', 'COORD', 'DISPLAYNAME', 'NAME', 'UID', 'IF_CLOSE', 'LAST_COM', 'LAST_INT', 'P_COUNTDIALOG', 'P_PAUSEBUTTON', 'P_STOPACTION', 'P_CLEARPENDINGACTION', 'P_LOGOUT', 'HINT_STOP', 'TUT_CLOSE', 'LAST_LOGIN_INFO', 'HEADICONS_GET', 'RUNENERGY', 'WEIGHT', 'P_TEMPRUN', 'PLAYERMEMBER', 'P_OPHELD']) P(op, '');
    P('GENDER', '', { prep: [[], ['gender=1']] });
    P('STAFFMODLEVEL', '', { prep: [[], ['staff=2']] });
    P('LOWMEM', '', { prep: [[], ['lowmem']] });
    P('BUSY', '', { prep: [[], ['delayed'], ['loggingout']] });
    P('BUSY2', '');
    P('AFK_EVENT', '', { prep: [[], ['afk'], ['afk', 'staff=1'], ['afk', 'staff=2'], ['staff=2'], ['afk', 'nodebug'], ['afk', 'staff=1', 'nodebug'], ['afk', 'staff=2', 'nodebug']] });
    P('STAT_TOTAL', '', { prep: [[], ['stats=60:50']] });
    P('FACESQUARE', 'C', { noalts: true, extra: ['N', 'C1'] });
    const TRIG = (list: number[]) => [[], ...list.map(t => [`trigger=${t}`])];
    P('LAST_ITEM', '', { prep: TRIG([T.OPHELD1, T.OPHELDU, T.OPHELDT, T.INV_BUTTON1, T.INV_BUTTOND, T.APOBJU, T.QUEUE]) });
    P('LAST_SLOT', '', { prep: TRIG([T.OPHELD1, T.OPHELDU, T.INV_BUTTON1, T.INV_BUTTOND, T.APOBJU, T.QUEUE]) });
    P('LAST_USEITEM', '', { prep: TRIG([T.OPHELD1, T.OPHELDU, T.OPHELDT, T.APOBJU, T.OPPLAYERU, T.INV_BUTTOND]) });
    P('LAST_USESLOT', '', { prep: TRIG([T.OPHELD1, T.OPHELDU, T.OPHELDT, T.APOBJU, T.OPPLAYERU, T.INV_BUTTOND]) });
    P('LAST_TARGETSLOT', '', { prep: TRIG([T.OPHELD1, T.INV_BUTTON1, T.INV_BUTTOND]) });
    P('MES', '', { strs: ['hello'], strAlts: [['']] });
    P('SAY', '', { strs: ['hello'], strAlts: [['']] });
    P('P_APRANGE', '5', { noalts: true, extra: ['0', 'N', '-2'] });
    P('P_ARRIVEDELAY', '', { prep: [[], ['lastmove=99'], ['lastmove=100'], ['lastmove=101']] });
    P('P_DELAY', '3', { noalts: true, extra: ['0', 'N', '-2'] });
    const OPS = ['1', '2', '5', '0', 'N', '6', '-2'];
    P('P_OPLOC', '1', { noalts: true, extra: OPS, setups: withEntity('l') });
    P('P_OPNPC', '1', { noalts: true, extra: OPS, setups: withEntity('n') });
    P('P_OPNPCT', '55', { noalts: true, extra: ['0', 'N'], setups: withEntity('n') });
    P('P_OPOBJ', '3', { noalts: true, extra: OPS, setups: withEntity('o') });
    P('P_OPPLAYER', '1', { noalts: true, extra: OPS, setups: ['-', 'p', 'pP', 'q', 'qQ', 'pq', 'pPq', 'pPqQ'] });
    P('P_OPPLAYERT', '55', { noalts: true, extra: ['0', 'N'], setups: ['-', 'p', 'pP', 'q', 'qQ', 'pq', 'pPq', 'pPqQ'] });
    P('HINT_NPC', '', { setups: withEntity('n') });
    P('HINT_PL', '', { setups: ['-', 'p', 'pP', 'q', 'qQ', 'pq', 'pPq', 'pPqQ'] });
    P('P_LOCMERGE', '10,20,C,CE', { noalts: true, extra: ['10,20,N,CE', '10,20,C,N', 'N,N,C,CE', '10,20,N,N'], setups: withEntity('l') });
    for (const op of ['P_TELEJUMP', 'P_TELEPORT']) P(op, 'C', { noalts: true, extra: ['N', 'C1', '0'] });
    P('P_WALK', 'C', { noalts: true, extra: ['N', 'C1'], prep: [['terrain']] });
    P('P_TRANSMOGRIFY', 'FIXNPC', { noalts: true, extra: ['N', '-2', 'NPCCOUNT', 'X', '0'] });
    P('SOUND_SYNTH', '5,1,0', { noalts: true, extra: ['N,1,0', '5,N,N', '0,0,0'], prep: [[], ['lowmem']] });
    const STATS = ['0', '3', '20', '21', 'N', '-2', '99'];
    for (const op of ['STAT', 'STAT_BASE']) P(op, '3', { noalts: true, extra: STATS, prep: [['stats=60:50']] });
    const SA = ['3,5,0', '3,0,10', '3,5,10', '3,0,0', '0,5,0', '20,5,0', '21,5,0', 'N,5,0', '3,N,0', '3,5,N', '3,300,0', '3,-5,0', '3,0,-10', '3,0,1000', 'N,N,N', '21,N,N'];
    for (const op of ['STAT_ADD', 'STAT_SUB', 'STAT_BOOST', 'STAT_DRAIN', 'STAT_HEAL']) P(op, SA[0], { noalts: true, extra: SA, setups: ['-', 'p', 'pP', 'qQ'], prep: [['stats=60:50'], ['stats=60:60'], ['stats=60:70'], ['stats=1:0']] });
    P('STAT_RANDOM', '3,10,200', { noalts: true, extra: ['3,0,0', '3,255,255', '3,128,128', '21,10,200', 'N,10,200', '3,N,N', '3,13000,13000', '21,255,255', '21,13000,13000', 'N,2147483647,2147483647', '99999,-5,65535'], setups: ['-', 'p', 'pP', 'qQ'], prep: [['stats=60:50'], ['stats=99:120'], ['stats=1:1']] });
    P('STAT_ADVANCE', '3,100', { noalts: true, extra: ['3,0', '3,N', 'N,100', '21,100', '-2,100', '3,-5', 'N,N'], setups: ['-', 'p', 'pP', 'qQ'] });
    P('SPOTANIM_PL', 'SPOT,50,0', { noalts: true, extra: ['SPOT,50,N', 'X,50,0', 'N,N,0', 'SPOT,N,5'] });
    P('P_PREVENTLOGOUT', '10', { noalts: true, extra: ['0', 'N'], strs: ['You cannot log out.'], strAlts: [['']] });
    P('HEALENERGY', '500', { noalts: true, extra: ['N', '0', '20000', '-20000', '-500'], prep: [['energy=5000']] });
    for (const op of ['HEADICONS_SET', 'P_ANIMPROTECT', 'ALLOWDESIGN', 'SET_SKILL_LEVEL', 'MINIMAP_TOGGLE']) P(op, '1', { noalts: true, extra: ['0', 'N', '2'] });
    P('P_RUN', '1', { noalts: true, extra: ['0', 'N', '2'] });
    P('SETGENDER', '1', { noalts: true, extra: ['0', 'N', '2'], prep: [[], ['gender=1']] });
    const kits: string[] = [];
    for (const k of [...IDKS, 'X', 'N', 'IDKCOUNT']) kits.push(`${k},3`);
    P('SETIDKIT', kits[0], { noalts: true, extra: kits, setups: ['-', 'p', 'pP', 'qQ'], prep: [[], ['gender=1']] });
    P('SETIDKCOLOUR', '2,5', { noalts: true, extra: ['0,5', '4,5', '5,5', '6,5', 'N,5', '2,N'] });
    P('SETSKINCOLOUR', '3', { noalts: true, extra: ['0', '7', '8', 'N', '100'] });
    for (const op of ['READYANIM', 'TURNANIM', 'WALKANIM', 'WALKANIM_B', 'WALKANIM_L', 'WALKANIM_R', 'RUNANIM']) P(op, 'SEQ', { noalts: true, extra: ['X', 'N', 'SEQCOUNT'] });
    P('TEXT_GENDER', '', { strs: ['he', 'she'], prep: [[], ['gender=1']] });
    // REVISION-SPECIFIC (e1dea19f): MIDI_SONG and MIDI_JINGLE name the track with a string at
    // this pin (PlayerOps.ts:796-816); playSong / playJingle look it up in the preloaded files.
    P('MIDI_SONG', '', { strs: ['Harmony'], strAlts: [[''], ['no such song'], ['scape_main']], prep: [[], ['lowmem']] });
    P('MIDI_JINGLE', '5', { noalts: true, extra: ['N', '0'], strs: ['advance attack'], strAlts: [[''], ['no_such_jingle']], prep: [[], ['lowmem']] });
    P('HINT_COORD', '2,C,100', { noalts: true, extra: ['2,N,100', 'N,C,N'] });
    P('P_EXACTMOVE', 'C,CE,10,20,1', { noalts: true, extra: ['N,CE,10,20,1', 'C,N,10,20,1', 'N,N,N,N,N', 'C,CE,N,N,N'] });
    P('DAMAGE', 'UID1,1,5', { noalts: true, extra: ['UID2,1,5', 'UIDX,1,5', 'N,1,5', 'UID1,N,5', 'UID1,3,5', 'UID1,1,N', 'UID1,0,0', 'N,N,N', 'UIDX,9,N', 'UIDX,9,5'], setups: ['-', 'p', 'pq', 'q'] });
    P('FINDHERO', '', { setups: ['-', 'p', 'q', 'pq', 'pPqQ'], prep: [[], ['hero'], ['heronobody']] });
    P('BOTH_HEROPOINTS', '5', { noalts: true, extra: ['N', '0'], setups: ['-', 'p', 'q', 'pq', 'pPqQ'] });
    P('SESSION_LOG', '1', { noalts: true, extra: ['0', 'N'], strs: ['something happened'] });
    C.obj('OBJ', C.ObjType.get(995));
    P('WEALTH_EVENT', '1,2,3', { noalts: true, extra: ['N,N,N'], strs: ['coins'], strAlts: [['no_such_obj'], ['']] });
    P('SET_PLAYER_OP', '1,0', { noalts: true, extra: ['8,7', '0,0', '9,0', '1,N', '1,8', 'N,0', '0,8'], strs: ['Attack'], strAlts: [['']] });
    P('HUNTALL', 'C,5,0', { noalts: true, extra: ['N,5,0', 'C,N,0', 'C,5,3', 'C,5,N', 'N,N,N', 'C,5,1', 'C,5,2'], setups: ['-', 'p'] });
    P('HUNTNEXT', '', { setups: ['-', 'p', 'pq', 'q'], prep: [[], ['world', 'hunted'], ['world', 'hunted', 'huntnext'], ['world', 'hunted', 'huntnext', 'huntnext'], ['hunted']] });
    // the iterator of an earlier tick (PlayerHuntAllCommandIterator, ScriptIterators.ts:209)
    P('HUNTNEXT', '', { operands: [0], setups: ['p'], prep: [['world', 'hunted', 'tick=101']] });
    // an operand past the pointer list of checkedHandler: `1 << undefined` asks for ActivePlayer
    P('COORD', '', { operands: [2], setups: ['-', 'p', 'q', 'pq'] });
    P('P_DELAY', '3', { operands: [2], noalts: true, setups: ['-', 'p', 'pP', 'q', 'qQ', 'pPq', 'pPqQ'] });

    // the interface commands
    for (const op of ['IF_OPENCHAT', 'IF_OPENMAIN', 'IF_OPENOVERLAY', 'IF_OPENSIDE', 'TUT_OPEN', 'IF_SETPLAYERHEAD', 'IF_ADDRESUMEBUTTON']) P(op, 'COM', { noalts: true, extra: ['N', '0'] });
    for (const op of ['IF_SETTABACTIVE', 'TUT_FLASH']) P(op, '3', { noalts: true, extra: ['N', '0'] });
    P('IF_OPENMAIN_SIDE', 'COM,COM2', { noalts: true, extra: ['N,COM2', 'COM,N', 'N,N'] });
    P('IF_SETCOLOUR', 'COM,16711935', { noalts: true, extra: ['N,5', 'COM,N', 'COM,0', 'N,N', 'COM,16777215'] });
    P('IF_SETHIDE', 'COM,1', { noalts: true, extra: ['COM,0', 'COM,2', 'N,1', 'COM,N', 'N,N'] });
    P('IF_SETOBJECT', 'COM,OBJ,100', { noalts: true, extra: ['N,OBJ,100', 'COM,X,100', 'COM,N,100', 'COM,OBJCOUNT,100', 'COM,OBJ,N', 'N,X,N', 'COM,X,N'] });
    P('IF_SETMODEL', 'COM,10', { noalts: true, extra: ['N,10', 'COM,N', 'N,N'] });
    P('IF_SETANIM', 'COM,SEQ', { noalts: true, extra: ['N,SEQ', 'COM,N', 'COM,X'] });
    P('IF_SETTAB', 'COM,3', { noalts: true, extra: ['N,3', 'COM,N', 'N,N'] });
    P('IF_SETNPCHEAD', 'COM,FIXNPC', { noalts: true, extra: ['N,FIXNPC', 'COM,X', 'COM,N', 'COM,NPCCOUNT', 'N,X'] });
    P('IF_SETPOSITION', 'COM,1,2', { noalts: true, extra: ['N,1,2', 'COM,N,N'] });
    P('IF_SETSCROLLPOS', 'COM,5', { noalts: true, extra: ['N,5', 'COM,N'] });
    // REVISION-SPECIFIC (e1dea19f): IF_SETRECOL and IF_SETRESUMEBUTTONS exist at this pin only
    // (PlayerOps.ts:686-692, :781-785).
    P('IF_SETRECOL', 'COM,100,200', { noalts: true, extra: ['N,100,200', 'COM,N,200', 'COM,100,N', 'N,N,N', 'COM,0,65535'] });
    P('IF_SETRESUMEBUTTONS', '1,2,3,4,5', { noalts: true, extra: ['N,N,N,N,N', 'COM,N,0,N,COM2'] });
    const TEXTS = [['plain'], [''], ['@red@one\\ntwo'], ['@red@one\\n@str@two\\nthree'], ['a\\nb'], ['@gre@x\\n\\n@blu@y\\nz'], ['@str@@bla@x\\ny'], ['one\\n@str@two'], ['@whi@a@red@b\\nc\\n@str@d@bla@e\\nf']];
    P('IF_SETTEXT', 'COM', { noalts: true, extra: ['N', '0'], strs: TEXTS[0], strAlts: TEXTS.slice(1), setups: ['-', 'p', 'pP', 'qQ'] });

    s.write(dir, 'ts225_playerops_vectors.txt', [
        ...DOC,
        '',
        'PlayerOps.ts. The first player stands at (3200, 3200, 0) in slot 1, the',
        'second one tile east in slot 2; a bound npc, loc and obj stand one, two and',
        'three tiles north of the first player (the second of each one tile further',
        'east). World.currentTick is 100. Preps act on every bound player:',
        '  trigger=N     the script\'s trigger',
        '  noaccess      the player is under protected access already',
        '  delayed / loggingout / lowmem / afk    the flag is set',
        '  lastmove=N    the tick of the last movement',
        '  gender=N staff=N energy=N stats=<base>:<current>',
        '  queued        PROC queued twice and weak-queued once; PROC0 on a timer',
        '                whose clock reads 7',
        '  hero          each bound player is the top damage dealer of the other',
        '                (of itself when alone); heronobody: a player who is gone',
        '  world         the players are in their zones',
        '  terrain       the collision of the ServerOps file',
        '  nodebug       Environment.NODE_DEBUG is off (it is on otherwise)',
        '  hunted        HUNTALL has run from (3200, 3200) with distance 5',
        '  huntnext      and HUNTNEXT once more',
        'JavaRandom.nextDouble() is fixed at 0.5 (STAT_RANDOM). P_WALK\'s route is',
        'written "route": only that one was queued is compared.'
    ]);
}
