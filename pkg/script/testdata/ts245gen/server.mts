// ServerOps: the world queries (clock, counts, collision, zones) and the
// map effects.
import ServerOps from '#/engine/script/handlers/ServerOps.js';
import * as rsmod from '@2004scape/rsmod-pathfinder';
import ZoneMap from '#/engine/zone/ZoneMap.js';
import { Suite, DOC, PREPS, IGNORE, resetHeader, tok, cfg, alts, TOK, World, W, Loc, EntityLifeCycle, CoordGrid, Environment, onWorldReset, FIX, uidOf, ScriptOpcode } from './harness.mts';
import * as C from './cfgs.mts';
import { paramTokens } from './pure.mts';

const X = FIX.x;
const Z = FIX.z;

/**
 * The terrain the collision commands are asked about: the nine zones around
 * the fixture are allocated (open ground) on levels 0 and 1, with
 *   - a line of blocked floor at x = X+3, z = Z-2 .. Z+2
 *   - a 1x1 loc that blocks walking and projectiles at (X-2, Z+3)
 *   - roof over (X+1, Z+1) and (X+2, Z+1)
 * Zones west of x = X+8 are free-to-play; the zone of (X, Z) is multiway.
 * The Go test builds the same in a collision.FlagMap.
 */
export function terrain(on: boolean) {
    for (let level = 0; level < 2; level++) {
        for (let zx = X - 8; zx <= X + 8; zx += 8) {
            for (let zz = Z - 8; zz <= Z + 8; zz += 8) {
                rsmod.deallocateIfPresent(zx, zz, level);
                if (on) rsmod.allocateIfAbsent(zx, zz, level);
            }
        }
    }
    const gm: any = World.gameMap;
    gm.freemap.clear();
    gm.multimap.clear();
    if (!on) return;
    for (let dz = -2; dz <= 2; dz++) rsmod.changeFloor(X + 3, Z + dz, 0, true);
    rsmod.changeLoc(X - 2, Z + 3, 0, 1, 1, true, false, true);
    rsmod.changeRoof(X + 1, Z + 1, 0, true);
    rsmod.changeRoof(X + 2, Z + 1, 0, true);
    for (let zx = X - 8; zx <= X; zx += 8) for (let zz = Z - 8; zz <= Z + 8; zz += 8) gm.freemap.add(ZoneMap.zoneIndex(zx, zz, 0));
    gm.multimap.add(ZoneMap.zoneIndex(X, Z, 0));
}

export function serverOps(dir: string) {
    resetHeader();
    for (const name of ['getPlayerByUid', 'getNpc', 'getTotalPlayers', 'getTotalNpcs']) IGNORE.W.add(name);
    onWorldReset(() => terrain(false));
    PREPS.terrain = () => terrain(true);
    PREPS.members = (_fx, arg) => {
        (Environment as any).NODE_MEMBERS = arg !== '0';
    };
    PREPS.tick = (_fx, arg) => {
        World.currentTick = Number(arg);
    };
    // the bound players and npcs take their places in the world: slots, zones
    PREPS.world = fx => {
        for (const p of [fx.P1, fx.P2]) if (p) World.gameMap.getZone(p.x, p.z, p.level).enter(p);
        for (const n of [fx.N1, fx.N2]) {
            if (n) {
                W.npcs.set(n.nid, n);
                World.gameMap.getZone(n.x, n.z, n.level).enter(n);
            }
        }
    };

    const s = new Suite(ServerOps, 'ServerOps');
    const pack = (level: number, x: number, z: number) => CoordGrid.packCoord(level, x, z);
    tok('C', pack(0, X, Z));
    tok('C1', pack(1, X, Z));
    tok('CE', pack(0, X + 10, Z + 5));
    tok('CNE', pack(0, X + 2, Z + 2));
    tok('CW', pack(0, X - 10, Z - 5));
    tok('CROOF', pack(0, X + 1, Z + 1));
    tok('CWALL', pack(0, X + 3, Z));
    tok('CBEHIND', pack(0, X + 5, Z));
    tok('CLOC', pack(0, X - 2, Z + 3));
    tok('CFAR', pack(0, X + 100, Z + 100));
    tok('CMAX', 2147483647);
    tok('C3', pack(3, X, Z));
    const COORDS = ['C', 'C1', 'CE', 'CNE', 'CW', 'CROOF', 'CWALL', 'CBEHIND', 'CLOC', 'CFAR', 'CMAX', 'C3', '0', 'N', '-2147483648'];
    const T = [[], ['terrain'], ['terrain', 'members=0'], ['members=0']];

    s.add('MAP_CLOCK', '', { setups: ['-'], prep: [[], ['tick=0'], ['tick=123456']] });
    s.add('MAP_MEMBERS', '', { setups: ['-'], prep: [[], ['members=0']] });
    s.add('PLAYERCOUNT', '', { setups: ['-', 'p', 'pq'] });

    const pairs: string[] = [];
    for (const a of COORDS) for (const b of COORDS) pairs.push(`${a},${b}`);
    s.add('DISTANCE', 'C,CE', { setups: ['-'], noalts: true, extra: pairs });
    s.add('LINEOFWALK', 'C,CNE', { setups: ['-'], noalts: true, extra: pairs.filter(p => !/CFAR|CMAX|C3|-2147483648/.test(p)), prep: T });
    s.add('LINEOFSIGHT', 'C,CNE', { setups: ['-'], noalts: true, extra: pairs.filter(p => !/CFAR|CMAX|C3|-2147483648/.test(p)), prep: T });
    const triples = ['C,CE,CNE', 'CW,CE,C', 'CW,CE,C1', 'C,CE,CW', 'C,C,C', 'C,C1,C', 'C1,C,C', 'C,C3,C1', 'CE,C,C', 'CW,CE,CFAR', 'N,CE,C', 'C,N,C', 'C,CE,N', 'N,N,N', '0,CMAX,C', '0,0,0', 'CW,CE,CE', 'CW,CE,CW'];
    s.add('INZONE', 'C,CE,CNE', { setups: ['-'], noalts: true, extra: triples });
    s.add('MAP_PLAYERCOUNT', 'CW,CE', { setups: ['-', 'p', 'pq'], noalts: true, extra: ['C,C', 'CE,CW', 'C,CNE', 'C1,C1', 'N,CE', 'CW,N', 'C,CFAR', '0,C'], prep: [[], ['world']] });
    for (const op of ['COORDX', 'COORDY', 'COORDZ']) s.add(op, 'C', { setups: ['-'], noalts: true, extra: COORDS });
    const moves: string[] = [];
    for (const c of ['C', 'C1', 'C3', 'CMAX', '0', 'N']) for (const d of ['0,0,0', '1,0,0', '0,1,0', '0,0,1', '-1,-1,-1', '20000,0,0', '0,0,20000', '0,4,0', '0,-1,0', '-5000,0,-5000', '16384,0,0', '0,3,0']) moves.push(`${c},${d}`);
    s.add('MOVECOORD', 'C,1,0,0', { setups: ['-'], noalts: true, extra: moves });

    const seqs = C.all<any>(C.SeqType);
    C.seq('SEQ', seqs.find(q => q.duration > 1));
    tok('SEQCOUNT', C.SeqType.count);
    s.add('SEQLENGTH', 'SEQ', { setups: ['-'], noalts: true, extra: ['X', 'N', 'SEQCOUNT'] });

    for (const op of ['MAP_BLOCKED', 'MAP_INDOORS']) s.add(op, 'C', { setups: ['-'], noalts: true, extra: COORDS, prep: T });
    s.add('MAP_MULTIWAY', 'C', { setups: ['-'], noalts: true, extra: COORDS, prep: [[], ['terrain']] });

    const spot = C.spotanim('SPOT', C.all<any>(C.SpotanimType)[3]);
    void spot;
    tok('SPOTCOUNT', C.SpotanimType.count);
    s.add('SPOTANIM_MAP', 'SPOT,C,50,10', { setups: ['-'], noalts: true, extra: ['SPOT,C1,0,0', 'SPOT,N,50,10', 'X,C,50,10', 'N,C,50,10', 'SPOTCOUNT,C,50,10', 'X,N,50,10', 'SPOT,C,N,N', 'SPOT,CMAX,50,10'] });
    tok('UID1', uidOf(1));
    tok('UID2', uidOf(2));
    tok('UIDX', uidOf(9));
    tok('UIDHASH', (5 << 11) | 1); // the first player's slot under another name hash
    const P9 = (first: string) => [`C,${first},SPOT,40,36,41,51,16,64`];
    s.add('PROJANIM_PL', P9('UID1')[0], { setups: ['-', 'p', 'pq'], noalts: true, extra: [...P9('UID2'), ...P9('UIDX'), ...P9('UIDHASH'), ...P9('N'), ...P9('0'), 'N,UID1,SPOT,40,36,41,51,16,64', 'C,UID1,X,40,36,41,51,16,64', 'N,UIDX,X,40,36,41,51,16,64', 'C,UIDX,X,40,36,41,51,16,64', 'C1,UID1,SPOT,N,N,N,N,N,N'] });
    // the bound npcs can be hunted: only an npc whose second op exists is (ScriptIterators.ts:216-222)
    const npcs = C.all<any>(C.NpcType);
    const npcT = npcs.find(n => n.op && n.op[1] && n.size === 1);
    FIX.npcType = npcT.id;
    C.npc('FIXNPC', npcT);
    const noOp = C.npc('NPCNOOP2', npcs.find(n => n.size === 1 && (!n.op || !n.op[1])));
    tok('NUID1', (FIX.npcType << 16) | 1);
    tok('NUID2', (FIX.npcType << 16) | 2);
    tok('NUIDTYPE', (77 << 16) | 1); // the first npc's slot under another type
    tok('NUIDX', 99);
    s.add('PROJANIM_NPC', P9('NUID1')[0], { setups: ['-', 'n', 'nm'], noalts: true, extra: [...P9('NUID2'), ...P9('NUIDTYPE'), ...P9('NUIDX'), ...P9('N'), 'N,NUID1,SPOT,40,36,41,51,16,64', 'C,NUID1,X,40,36,41,51,16,64', 'N,NUIDX,X,40,36,41,51,16,64', 'C,NUIDX,X,40,36,41,51,16,64'], prep: [['world']] });
    s.add('PROJANIM_MAP', 'C,CE,SPOT,40,36,41,51,16,64', { setups: ['-'], noalts: true, extra: ['N,CE,SPOT,40,36,41,51,16,64', 'C,N,SPOT,40,36,41,51,16,64', 'C,CE,X,40,36,41,51,16,64', 'N,N,X,40,36,41,51,16,64', 'C1,C,SPOT,0,0,0,0,0,0', 'C,C1,SPOT,N,N,N,N,N,N'] });

    s.add('WORLD_DELAY', '', { setups: ['-'] });
    s.add('WORLD_DELAY', '5', { setups: ['-'], noalts: true, extra: ['0', 'N'] });

    // locs for MAP_LOCADDUNSAFE: a 2x3 loc at (X+4, Z+4), the same turned a quarter at
    // (X-6, Z-6), a removed (inactive) one at (X+1, Z-4), a removed wall at (X-3, Z+1), and a loc
    // whose type is not `active` at (X+6, Z-1)
    const locs = C.all<any>(C.LocType);
    const big = C.loc('LOCBIG', locs.find(l => l.width === 2 && l.length === 3 && l.active === 1));
    const small = C.loc('LOCSMALL', locs.find(l => l.width === 1 && l.length === 1 && l.active === 1));
    const passive = C.loc('LOCPASSIVE', locs.find(l => l.width === 1 && l.length === 1 && l.active === 0));
    const LOCS: [string, number, number, any, number, number, boolean][] = [
        ['big', X + 4, Z + 4, big, 10, 0, true],
        ['bigturned', X - 6, Z - 6, big, 10, 1, true],
        ['removed', X + 1, Z - 4, small, 10, 0, false],
        ['removedwall', X - 3, Z + 1, small, 0, 0, false],
        ['passive', X + 6, Z - 1, passive, 10, 0, true]
    ];
    for (const [name, x, z, type, shape, angle, active] of LOCS) cfg('fixloc', { name, x, z, level: 0, type: type.id, shape, angle, width: type.width, length: type.length, active });
    PREPS.locs = () => {
        for (const [, x, z, type, shape, angle, active] of LOCS) {
            const loc: any = new Loc(0, x, z, type.width, type.length, EntityLifeCycle.RESPAWN, type.id, shape, angle);
            World.gameMap.getZone(x, z, 0).addStaticLoc(loc);
            loc.isActive = active;
        }
    };
    const spots: string[] = [];
    const sp = (x: number, z: number, level = 0) => {
        const name = `L_${x - X}_${z - Z}_${level}`.replace(/-/g, 'm');
        tok(name, pack(level, x, z));
        spots.push(name);
    };
    for (const [x, z] of [[X + 4, Z + 4], [X + 5, Z + 6], [X + 6, Z + 4], [X + 5, Z + 7], [X - 6, Z - 6], [X - 4, Z - 5], [X - 3, Z - 6], [X - 6, Z - 4], [X + 1, Z - 4], [X - 3, Z + 1], [X + 6, Z - 1], [X, Z]]) sp(x, z);
    sp(X + 4, Z + 4, 1);
    spots.push('N', 'CFAR');
    s.add('MAP_LOCADDUNSAFE', spots[0], { setups: ['-'], noalts: true, extra: spots, prep: [['locs'], []] });

    Math.random = () => 0.5;
    const sq: string[] = [];
    for (const c of ['C', 'CE', 'C1']) for (const r of ['0,0', '0,1', '1,1', '1,2', '2,4', '0,6', '3,3', '2,1']) for (const t of ['0', '1', '2']) sq.push(`${c},${r},${t}`);
    sq.push('C,N,1,2', 'C,0,N,2', 'C,0,1,3', 'C,0,1,N', 'N,0,1,2', 'N,N,N,N', 'N,0,1,3', 'C,N,N,9', 'C,0,-2,9', 'CMAX,0,1,2');
    s.add('MAP_FINDSQUARE', 'C,0,1,2', { setups: ['-'], noalts: true, extra: sq, prep: T });

    // the counts
    s.add('NPCCOUNT', '', { setups: ['-', 'n', 'nm'], prep: [[], ['world']] });
    s.add('ZONECOUNT', '', { setups: ['-', 'pn'], prep: [[], ['world'], ['locs']] });
    s.add('LOCCOUNT', '', { setups: ['-'], prep: [[], ['locs']] });
    s.add('OBJCOUNT', '', { setups: ['-'] });

    // the hunt commands. hunted: HUNTALL has run from the first player's tile with distance 5 and
    // no visibility test; npchunted: NPC_HUNTALL the same; huntnext / npchuntnext: and one step
    PREPS.hunted = fx => {
        for (const v of [pack(0, X, Z), 5, 0]) fx.state.pushInt(v);
        ServerOps[ScriptOpcode.HUNTALL](fx.state);
    };
    PREPS.npchunted = fx => {
        for (const v of [pack(0, X, Z), 5, 0]) fx.state.pushInt(v);
        ServerOps[ScriptOpcode.NPC_HUNTALL](fx.state);
    };
    const step = (op: number) => (fx: any) => {
        const operand = fx.state.script.intOperands[0];
        fx.state.script.intOperands[0] = 0;
        ServerOps[op](fx.state);
        fx.state.isp = 0;
        fx.state.script.intOperands[0] = operand;
    };
    PREPS.huntnext = step(ScriptOpcode.HUNTNEXT);
    PREPS.npchuntnext = step(ScriptOpcode.NPC_HUNTNEXT);
    // the second npc is of a type that has no second op
    PREPS.npcnoop = fx => {
        if (fx.N2) fx.N2.type = noOp.id;
    };
    const H = ['C,5,1', 'C,5,2', 'C,5,3', 'C,5,N', 'N,5,0', 'C,N,0', 'C,0,0', 'CFAR,5,0', 'C1,5,0', 'N,N,3', 'C,N,3', 'CE,5,0', 'CE,20,0', 'CBEHIND,5,1', 'CBEHIND,5,2'];
    const HP = [['world'], [], ['world', 'terrain']];
    s.add('HUNTALL', 'C,5,0', { setups: ['-', 'p', 'pq'], noalts: true, extra: H, prep: HP });
    s.add('HUNTNEXT', '', { operands: [0, 1], setups: ['-', 'p', 'pq', 'q'], prep: [[], ['world', 'hunted'], ['world', 'hunted', 'huntnext'], ['world', 'hunted', 'huntnext', 'huntnext'], ['hunted'], ['world', 'hunted', 'tick=101']] });
    // an npc iterator stepped by HUNTNEXT, and the other way round
    s.add('HUNTNEXT', '', { operands: [0, 1], setups: ['pn', 'p'], prep: [['world', 'npchunted']] });
    for (const op of ['NPC_HUNT', 'NPC_HUNTALL']) s.add(op, 'C,5,0', { operands: [0, 1], setups: ['-', 'n', 'nm'], noalts: true, extra: H, prep: [...HP, ['world', 'npcnoop']] });
    s.add('NPC_HUNTNEXT', '', { operands: [0, 1], setups: ['-', 'n', 'nm', 'm'], prep: [[], ['world', 'npchunted'], ['world', 'npchunted', 'npchuntnext'], ['world', 'npchunted', 'npchuntnext', 'npchuntnext'], ['npchunted'], ['world', 'npchunted', 'tick=101'], ['world', 'npcnoop', 'npchunted']] });
    s.add('NPC_HUNTNEXT', '', { operands: [0, 1], setups: ['pn', 'n'], prep: [['world', 'hunted']] });

    // STRUCT_PARAM
    const params = C.all<any>(C.ParamType);
    const structs = C.all<any>(C.StructType);
    const st: any = structs.find(t => t.params && [...t.params.keys()].some(k => params[k].isString()) && [...t.params.keys()].some(k => !params[k].isString())) ?? structs.find(t => t.params && t.params.size > 0);
    C.struct('STRUCT', st);
    tok('STRUCTCOUNT', C.StructType.count);
    const SPAR = paramTokens(st.params, 'S');
    const sextra: string[] = [];
    for (const st2 of ['STRUCT', 'X', 'N', 'STRUCTCOUNT']) for (const p of SPAR) sextra.push(`${st2},${p}`);
    s.add('STRUCT_PARAM', `STRUCT,${SPAR[0]}`, { setups: ['-'], noalts: true, extra: sextra });

    // the SPLIT_* commands
    const ANY = ['-'];
    C.font('FONT', 1);
    C.font('FONTQ', 3);
    tok('FONTCOUNT', C.FontType.count);
    const mes = C.mesanim('MESANIM', C.all<any>(C.MesanimType)[0]);
    alts('FONT', ['FONTQ', 'FONTCOUNT', 'N', 'X']);
    const TEXTS = [
        ['The quick brown fox jumps over the lazy dog and keeps running until the line is far too long to fit.'],
        [''],
        ['short'],
        [`<p,${mes.debugname}>Hello there, adventurer. What brings you to these parts on such a fine day?`],
        ['<p,nosuchmesanim>Hello'],
        ['<p,unterminated'],
        ['one|two|three'],
        ['@red@coloured text that is long enough to wrap around the line at least once or twice, I hope'],
        ['supercalifragilisticexpialidociousandthensomemorewithoutanyspacesatallinthisverylongword'],
        ['a  b'],
        [' leading'],
        ['trailing '],
        ['|'],
        ['@str@struck @bla@text that is long enough to wrap around the line at least once or twice']
    ];
    // linesPerPage <= 0 cannot be run: `while (lines.length > 0) pages.push(lines.splice(0, linesPerPage))`
    // (ServerOps.ts:223-225) never ends and the process dies out of memory.
    s.add('SPLIT_INIT', '200,2,FONT', { setups: ANY, noalts: true, extra: ['0,2,FONT', 'N,2,FONT', '200,1,FONT', '50,3,FONT', '2147483647,4,FONT', '200,2,FONTQ', '200,2,FONTCOUNT', '200,2,N', '200,2,X'], strs: TEXTS[0], strAlts: TEXTS.slice(1) });
    PREPS.split = (fx, arg) => {
        fx.state.splitPages = arg === 'two' ? [['a', 'b'], ['c']] : arg === 'four' ? [['a', 'b', 'c', 'd']] : arg === 'emptypage' ? [[]] : [];
        fx.state.splitMesanim = arg === 'none' ? -1 : mes.id;
    };
    PREPS.splitanim = (fx, arg) => {
        fx.state.splitMesanim = Number(arg in TOK ? TOK[arg] : arg);
    };
    const pages = [['split=two'], ['split=none'], ['split=four'], ['split=emptypage'], ['split=two', 'splitanim=-1'], ['split=two', 'splitanim=X']];
    s.add('SPLIT_GET', '0,0', { setups: ANY, noalts: true, extra: ['0,1', '1,0', '0,2', '1,1', '2,0', 'N,0', '0,N', '99,99'], prep: pages.slice(0, 2) });
    s.add('SPLIT_PAGECOUNT', '', { setups: ANY, prep: pages.slice(0, 2) });
    s.add('SPLIT_LINECOUNT', '0', { setups: ANY, noalts: true, extra: ['1', '2', 'N'], prep: pages.slice(0, 2) });
    s.add('SPLIT_GETANIM', '0', { setups: ANY, noalts: true, extra: ['1', '2', 'N'], prep: pages });

    s.write(dir, 'ts245_serverops_vectors.txt', [
        ...DOC,
        '',
        'ServerOps.ts. World.currentTick is 100 unless prep tick=N says otherwise;',
        'members=0 runs the call on a free world.',
        'prep terrain allocates the nine zones around the first player on levels 0',
        'and 1 as open ground, then: blocked floor at x+3, z-2..z+2; a loc blocking',
        'walk and projectiles at (x-2, z+3); roof over (x+1, z+1) and (x+2, z+1);',
        'the zones west of x+8 free-to-play; the zone of (x, z) multiway. Without',
        'it no zone is allocated at all. prep world puts the bound players and npcs',
        'into their zones and the npcs into the npc list. prep locs puts the',
        '"#cfg fixloc" locs into their zones. Math.random() is fixed at 0.5',
        '(MAP_FINDSQUARE). prep hunted: HUNTALL has run from the first player\'s tile',
        'with distance 5 and no visibility test; npchunted: NPC_HUNTALL the same;',
        'huntnext / npchuntnext: and HUNTNEXT / NPC_HUNTNEXT once more; npcnoop: the',
        'second npc is of type NPCNOOP2, which has no second op. prep split=two:',
        'splitPages [["a","b"],["c"]] with the mesanim bound; split=four: one page of',
        'four lines; split=emptypage: one page of none; split=none: no pages, no',
        'mesanim; splitanim=<id> overrides the mesanim.'
    ]);
}
