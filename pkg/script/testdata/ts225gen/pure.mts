// NumberOps, StringOps, DebugOps, EnumOps, StructOps, the *ConfigOps and
// DbOps: commands that read no entity.
import NumberOps from '#/engine/script/handlers/NumberOps.js';
import StringOps from '#/engine/script/handlers/StringOps.js';
import DebugOps from '#/engine/script/handlers/DebugOps.js';
import EnumOps from '#/engine/script/handlers/EnumOps.js';
import StructOps from '#/engine/script/handlers/StructOps.js';
import LocConfigOps from '#/engine/script/handlers/LocConfigOps.js';
import NpcConfigOps from '#/engine/script/handlers/NpcConfigOps.js';
import ObjConfigOps from '#/engine/script/handlers/ObjConfigOps.js';
import DbOps from '#/engine/script/handlers/DbOps.js';
import JavaRandom from '#/util/JavaRandom.js';
import { Suite, DOC, PREPS, alts, resetHeader, tok, TOK } from './harness.mts';
import * as C from './cfgs.mts';

const ANY = ['-'];

export function numberOps(dir: string) {
    resetHeader();
    (JavaRandom as any).nextDouble = () => 0.5;
    const s = new Suite(NumberOps, 'NumberOps');
    const BIN = ['7,2', '-7,2', '7,-2', '-7,-2', '0,0', '7,0', '0,7', '-7,0', '2147483647,1', '-2147483648,-1', '-2147483648,1', '2147483647,2147483647', '-2147483648,-2147483648', '65536,65536', '46341,46341', '123456789,987654321', 'N,N', '1,N'];
    for (const op of ['ADD', 'SUB', 'MULTIPLY', 'DIVIDE', 'MODULO', 'AND', 'OR', 'MIN', 'MAX', 'ADDPERCENT']) s.add(op, '7,2', { setups: ANY, noalts: true, extra: BIN });
    s.add('ADDPERCENT', '100,50', { setups: ANY, noalts: true, extra: ['100,-50', '99,33', '-99,33', '2147483647,100', '21474837,100', '21474836,100', '1000000,5000', '7,-100', '7,-200'] });
    const RND = ['10', '1', '0', 'N', '-10', '-11', '2147483647', '-2147483648', '255', '3'];
    s.add('RANDOM', '10', { setups: ANY, noalts: true, extra: RND });
    s.add('RANDOMINC', '10', { setups: ANY, noalts: true, extra: RND });
    s.add('INTERPOLATE', '0,100,0,10,5', { setups: ANY, noalts: true, extra: ['0,100,0,10,0', '0,100,0,10,10', '0,100,0,10,15', '0,100,0,10,-5', '100,0,0,10,5', '0,100,5,5,5', '0,100,5,5,7', '0,0,0,0,0', '1,99,1,99,50', '0,7,0,3,2', '7,0,0,3,2', '0,-7,0,3,2', '0,2147483647,0,2,1', '-2147483648,2147483647,0,1,1', '10,20,10,0,5'] });
    const BIT = ['0,0', '0,1', '0,31', '0,32', '0,33', '0,63', '0,64', '0,N', '-1,0', '-1,31', '-1,32', '5,2', '5,1', '2147483647,31', '-2147483648,31', '1,-31', '1,-32'];
    for (const op of ['SETBIT', 'CLEARBIT', 'TESTBIT', 'TOGGLEBIT']) s.add(op, '5,0', { setups: ANY, noalts: true, extra: BIT });
    s.add('POW', '2,10', { setups: ANY, noalts: true, extra: ['2,30', '2,31', '2,32', '2,33', '2,63', '2,64', '2,-1', '2,0', '0,0', '0,5', '0,-1', '-2,3', '-2,31', '-2,32', '10,9', '10,10', '3,20', '3,21', '1,2147483647', '-1,2147483647', '-1,2147483646', '2147483647,2', '46341,2', '7,1', '2,1024', '-2,1023'] });
    s.add('INVPOW', '16,2', { setups: ANY, noalts: true, extra: ['27,3', '16,4', '32,5', '-8,3', '-16,2', '-16,4', '-32,5', '0,2', '5,0', '0,0', '5,1', '-5,1', '5,-1', '5,-2', '100,7', '2147483647,2', '2147483647,3', '2147483647,31', '15,2', '26,3', '28,3', '1000000,3', '1000,3', '125,3', '64,6', '729,6', '2,N'] });
    // every perfect n-th power an int can hold, n >= 5 (the Math.pow branch), with its two neighbours
    const roots: string[] = [];
    for (let n2 = 5; n2 <= 31; n2++) {
        for (let k = 2; k ** n2 <= 2147483647; k++) roots.push(`${k ** n2},${n2}`, `${k ** n2 - 1},${n2}`, `${k ** n2 + 1},${n2}`, `${k ** n2},-${n2}`);
    }
    s.add('INVPOW', '1,5', { setups: ANY, noalts: true, extra: [...roots, '1,-5', '1,31', '2147483647,5', '2147483647,-5', '-32,5', '-32,-5', '2,32', '2,100'] });
    // results of 2^53 and more are not exact; TS takes them from the host's libm
    s.add('POW', '3,34', { setups: ANY, noalts: true, extra: ['3,40', '7,30', '10,20', '-59,22', '-58,11', '-41,10', '-34,13', '5,23', '5,24', '6,21', '10,16', '10,17', '-3,34', '3,53', '2,84', '6,33'] });
    s.add('SCALE', '10,3,6', { setups: ANY, noalts: true, extra: ['10,0,6', '0,0,0', '-10,3,6', '10,-3,6', '10,3,-6', '7,2,1', '-7,2,1', '2147483647,2,2', '2147483647,1,2', '100000,7,100000', '46341,3,46341', '1,3,1', '2,3,1'] });
    s.add('BITCOUNT', '5', { setups: ANY, noalts: true, extra: ['0', '1', '255', 'N', '-2147483648', '2147483647', '1431655765'] });
    const RANGE = ['0,0,3', '0,3,0', '0,0,31', '0,0,32', '0,31,31', '0,0,0', '-1,4,7', '0,N,3', '0,3,N', '0,32,35', '255,4,7', '-1,0,31', '-1,31,0', '0,5,36', '0,30,33', '-1,30,33', '0,0,63', '0,0,64', '0,-2,-1'];
    for (const op of ['SETBIT_RANGE', 'CLEARBIT_RANGE', 'GETBIT_RANGE']) s.add(op, '255,0,3', { setups: ANY, noalts: true, extra: RANGE });
    s.add('SETBIT_RANGE_TOINT', '0,5,0,3', { setups: ANY, noalts: true, extra: ['0,99,0,3', '0,15,0,3', '0,16,0,3', '0,5,3,0', '0,5,0,31', '0,5,0,32', '0,5,1,32', '-1,0,4,7', '-1,5,4,7', '0,-1,0,3', '0,-1,0,31', '0,2147483647,0,30', '0,2147483647,0,31', '0,5,28,31', '0,99,28,31', '0,5,32,35', '0,5,N,3', '0,5,3,N', '0,5,0,N', '0,1,31,31', '0,2,31,31', '0,5,0,0', '0,0,0,0', '255,0,0,7', '0,5,0,33', '0,99,30,33'] });
    const ANG = ['0', '1', '4096', '8192', '12288', '16383', '16384', '16385', '2048', '1000', 'N', '-4096', '32768', '100000', '-100000', '2147483647', '-2147483648'];
    s.add('SIN_DEG', '0', { setups: ANY, noalts: true, extra: ANG });
    s.add('COS_DEG', '0', { setups: ANY, noalts: true, extra: ANG });
    s.add('ATAN2_DEG', '1,1', { setups: ANY, noalts: true, extra: ['0,1', '1,0', '0,0', '-1,1', '1,-1', '-1,-1', '0,-1', '-1,0', '100,-100', '3,4', '4,3', '-3,4', '2147483647,1', '1,2147483647', '-2147483648,-2147483648'] });
    s.add('ABS', '5', { setups: ANY, noalts: true, extra: ['-5', '0', '-2147483648', '2147483647', 'N'] });
    // the two clock commands: only how many ints they push can be compared
    s.add('DATE_MINUTES', '', { setups: ANY, mask: true });
    s.add('DATE_RUNEDAY', '', { setups: ANY, mask: true });
    s.write(dir, 'ts225_numberops_vectors.txt', [...DOC, '', 'NumberOps.ts. JavaRandom.nextDouble() is fixed at 0.5 (RANDOM, RANDOMINC).', 'DATE_MINUTES and DATE_RUNEDAY read the clock: their result is written "*".']);
}

export function stringOps(dir: string) {
    resetHeader();
    const s = new Suite(StringOps, 'StringOps');
    C.font('FONT', 1);
    C.font('FONTQ', 3);
    tok('FONTCOUNT', C.FontType.count);
    const mes = C.mesanim('MESANIM', C.all<any>(C.MesanimType)[0]);
    alts('FONT', ['FONTQ', 'FONTCOUNT', 'N', 'X']);
    const NUMS = ['0', '5', '-5', 'N', '2147483647', '-2147483648'];
    s.add('APPEND_NUM', '5', { setups: ANY, noalts: true, extra: NUMS, strs: ['x'], strAlts: [['']] });
    s.add('APPEND_SIGNNUM', '5', { setups: ANY, noalts: true, extra: NUMS, strs: ['x'], strAlts: [['']] });
    s.add('APPEND', '', { setups: ANY, strs: ['ab', 'cd'], strAlts: [['', ''], ['ab', ''], ['', 'cd'], ['é', 'ÿ']] });
    s.add('LOWERCASE', '', { setups: ANY, strs: ['HeLLo W0rld'], strAlts: [[''], ['ÀÉÎ'], ['ÞÐ×÷ßÿ'], ['abc'], ['µ¿ÀÁÂÃÄÅÆÇÈÉÊËÌÍÎÏÑÒÓÔÕÖØÙÚÛÜÝ']] });
    s.add('TOSTRING', '5', { setups: ANY, noalts: true, extra: NUMS });
    s.add('COMPARE', '', { setups: ANY, strs: ['abc', 'abd'], strAlts: [['abc', 'abc'], ['abd', 'abc'], ['abc', 'abcd'], ['abcd', 'abc'], ['', ''], ['', 'a'], ['a', ''], ['A', 'a'], ['a', 'é'], ['é', 'a'], ['é', 'ÿ'], ['aé', 'aÿ'], ['\u0080', '\u00ff']] });
    s.add('TEXT_SWITCH', '1', { setups: ANY, noalts: true, extra: ['0', '2', 'N'], strs: ['yes', 'no'] });
    s.add('APPEND_CHAR', '65', { setups: ANY, noalts: true, extra: ['0', '32', '233', '255', '256', '8364', '65535', '65536', '65601', 'N', '128512', '-2147483648'], strs: ['x'], strAlts: [['']] });
    s.add('STRING_LENGTH', '', { setups: ANY, strs: ['hello'], strAlts: [[''], ['é'], ['aéb']] });
    s.add('SUBSTRING', '1,3', { setups: ANY, noalts: true, extra: ['0,5', '0,0', '3,1', '-1,3', 'N,N', '2,99', '99,100', '5,5', '0,N', '4,2', '-5,-2', '1,2'], strs: ['hello'], strAlts: [[''], ['éàx']] });
    s.add('STRING_INDEXOF_CHAR', '108', { setups: ANY, noalts: true, extra: ['104', '111', '122', '0', 'N', '65644', '233', '128512'], strs: ['hello'], strAlts: [[''], ['éaÿ']] });
    s.add('STRING_INDEXOF_STRING', '', { setups: ANY, strs: ['ll', 'hello'], strAlts: [['', 'hello'], ['hello', 'll'], ['z', 'hello'], ['', ''], ['o', 'hello'], ['hello', 'hello'], ['é', 'aéb'], ['b', 'aéb']] });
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
    // (StringOps.ts:91-93) never ends and the process dies out of memory.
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
    s.write(dir, 'ts225_stringops_vectors.txt', [...DOC, '', 'StringOps.ts. prep split=two: splitPages [["a","b"],["c"]] with the mesanim', 'bound; split=four: one page of four lines; split=emptypage: one page of', 'none; split=none: no pages, no mesanim; splitanim=<id> overrides the mesanim.']);
}

export function debugOps(dir: string) {
    resetHeader();
    const s = new Suite(DebugOps, 'DebugOps');
    s.add('ERROR', '', { setups: ANY, strs: ['boom'], strAlts: [['']] });
    s.add('CONSOLE', '', { setups: ANY, strs: ['hello'], strAlts: [['']] });
    s.add('TIMESPENT', '', { setups: ANY });
    s.add('GETTIMESPENT', '1', { setups: ANY, noalts: true, extra: ['0', 'N', '2'], mask: true });
    s.write(dir, 'ts225_debugops_vectors.txt', [...DOC, '', 'DebugOps.ts. GETTIMESPENT reads the clock: its result is written "*".']);
}

export function enumOps(dir: string) {
    resetHeader();
    const s = new Suite(EnumOps, 'EnumOps');
    const es: any = C.EnumType.configs.find((e: any) => e.outputtype === 115 && e.values.size > 1);
    const ei: any = C.EnumType.configs.find((e: any) => e.outputtype !== 115 && e.values.size > 1 && e.defaultInt !== [...e.values.values()][0]);
    C.enumType('ENUMSTR', es);
    C.enumType('ENUMINT', ei);
    tok('ENUMCOUNT', C.EnumType.count);
    const ks = [...es.values.keys()][1];
    const ki = [...ei.values.keys()][1];
    const absent = (e: any) => {
        let k = 12345;
        while (e.values.has(k)) k++;
        return k;
    };
    s.add('ENUM', `${es.inputtype},${es.outputtype},ENUMSTR,${ks}`, {
        setups: ANY,
        noalts: true,
        extra: [
            `${es.inputtype},${es.outputtype},ENUMSTR,${absent(es)}`,
            `${es.inputtype},${es.outputtype},ENUMSTR,N`,
            `${ei.inputtype},${ei.outputtype},ENUMINT,${ki}`,
            `${ei.inputtype},${ei.outputtype},ENUMINT,${absent(ei)}`,
            `${ei.inputtype},${ei.outputtype},ENUMINT,N`,
            `${es.inputtype + 1},${es.outputtype},ENUMSTR,${ks}`,
            `${es.inputtype},${es.outputtype + 1},ENUMSTR,${ks}`,
            `0,0,ENUMSTR,${ks}`,
            `${ei.inputtype},${ei.outputtype + 1},ENUMINT,${ki}`,
            `${es.inputtype},${es.outputtype},X,${ks}`,
            `${es.inputtype},${es.outputtype},N,${ks}`,
            `${es.inputtype},${es.outputtype},ENUMCOUNT,${ks}`,
            `0,0,X,0`,
            `N,N,N,N`
        ]
    });
    s.add('ENUM_GETOUTPUTCOUNT', 'ENUMSTR', { setups: ANY, noalts: true, extra: ['ENUMINT', 'X', 'N', 'ENUMCOUNT'] });
    s.write(dir, 'ts225_enumops_vectors.txt', [...DOC, '', 'EnumOps.ts.']);
}

function paramTokens(holderParams: Map<number, any> | null, prefix: string): string[] {
    const params = C.all<any>(C.ParamType);
    const has = (id: number) => !!holderParams && holderParams.has(id);
    const out: string[] = [];
    const put = (name: string, p: any) => {
        if (p) {
            C.param(prefix + name, p);
            out.push(prefix + name);
        }
    };
    put('PINT', params.find(p => !p.isString() && has(p.id)));
    put('PSTR', params.find(p => p.isString() && has(p.id)));
    put('PINTDEF', params.find(p => !p.isString() && !has(p.id)));
    put('PSTRDEF', params.find(p => p.isString() && !has(p.id) && p.defaultString !== null));
    put('PSTRNULL', params.find(p => p.isString() && !has(p.id) && p.defaultString === null));
    tok('PARAMCOUNT', C.ParamType.count);
    return [...out, 'X', 'N', 'PARAMCOUNT'];
}

export function structOps(dir: string) {
    resetHeader();
    const s = new Suite(StructOps, 'StructOps');
    const params = C.all<any>(C.ParamType);
    const structs = C.all<any>(C.StructType);
    const st: any = structs.find(t => t.params && [...t.params.keys()].some(k => params[k].isString()) && [...t.params.keys()].some(k => !params[k].isString())) ?? structs.find(t => t.params && t.params.size > 0);
    C.struct('STRUCT', st);
    tok('STRUCTCOUNT', C.StructType.count);
    const P = paramTokens(st.params, 'S');
    const extra: string[] = [];
    for (const st2 of ['STRUCT', 'X', 'N', 'STRUCTCOUNT']) for (const p of P) extra.push(`${st2},${p}`);
    s.add('STRUCT_PARAM', `STRUCT,${P[0]}`, { setups: ANY, noalts: true, extra });
    s.write(dir, 'ts225_structops_vectors.txt', [...DOC, '', 'StructOps.ts.']);
}

export function configOps(dir: string) {
    // LocConfigOps
    resetHeader();
    let s = new Suite(LocConfigOps, 'LocConfigOps');
    const locs = C.all<any>(C.LocType);
    const lp = C.loc('LOCP', locs.find(l => l.params && l.params.size > 1 && l.name && l.desc));
    const ids = ['LOCP'];
    const putLoc = (name: string, l: any) => {
        if (l) {
            C.loc(name, l);
            ids.push(name);
        }
    };
    putLoc('LOCNONAME', locs.find(l => !l.name));
    putLoc('LOCNODESC', locs.find(l => l.name && !l.desc));
    putLoc('LOCBIG', locs.find(l => l.width > 1 && l.length > 1 && l.width !== l.length && l.category !== -1));
    tok('LOCCOUNT', C.LocType.count);
    ids.push('X', 'N', 'LOCCOUNT');
    for (const op of ['LC_NAME', 'LC_CATEGORY', 'LC_DESC', 'LC_DEBUGNAME', 'LC_WIDTH', 'LC_LENGTH']) s.add(op, 'LOCP', { setups: ANY, noalts: true, extra: ids });
    let P = paramTokens(lp.params, 'L');
    let extra: string[] = [];
    for (const a of ids) for (const p of P) extra.push(`${a},${p}`);
    s.add('LC_PARAM', `LOCP,${P[0]}`, { setups: ANY, noalts: true, extra });
    s.write(dir, 'ts225_locconfigops_vectors.txt', [...DOC, '', 'LocConfigOps.ts.']);

    // NpcConfigOps
    resetHeader();
    s = new Suite(NpcConfigOps, 'NpcConfigOps');
    const npcs = C.all<any>(C.NpcType);
    const np = C.npc('NPCP', npcs.find(n => n.params && n.params.size > 1 && n.name && n.desc && n.op && n.op.some((o: any) => o) && n.op.some((o: any) => !o)));
    const nids = ['NPCP'];
    const putNpc = (name: string, n: any) => {
        if (n) {
            C.npc(name, n);
            nids.push(name);
        }
    };
    putNpc('NPCNONAME', npcs.find(n => n.name === null));
    putNpc('NPCEMPTYNAME', npcs.find(n => n.name === ''));
    putNpc('NPCNODESC', npcs.find(n => n.name && !n.desc));
    putNpc('NPCNOOP', npcs.find(n => !n.op));
    putNpc('NPCBIG', npcs.find(n => n.size > 1 && n.category !== -1 && n.vislevel > 0));
    tok('NPCCOUNT', C.NpcType.count);
    nids.push('X', 'N', 'NPCCOUNT');
    for (const op of ['NC_NAME', 'NC_CATEGORY', 'NC_DESC', 'NC_DEBUGNAME', 'NC_SIZE', 'NC_VISLEVEL']) s.add(op, 'NPCP', { setups: ANY, noalts: true, extra: nids });
    P = paramTokens(np.params, 'N');
    extra = [];
    for (const a of nids) for (const p of P) extra.push(`${a},${p}`);
    s.add('NC_PARAM', `NPCP,${P[0]}`, { setups: ANY, noalts: true, extra });
    extra = [];
    for (const a of nids) for (const o of ['1', '2', '3', '4', '5', '0', 'N', '6', '-2', '100']) extra.push(`${a},${o}`);
    s.add('NC_OP', 'NPCP,1', { setups: ANY, noalts: true, extra });
    s.write(dir, 'ts225_npcconfigops_vectors.txt', [...DOC, '', 'NpcConfigOps.ts.']);

    // ObjConfigOps
    resetHeader();
    s = new Suite(ObjConfigOps, 'ObjConfigOps');
    const objs = C.all<any>(C.ObjType);
    const op = C.obj('OBJP', objs.find(o => o.params && o.params.size > 1 && o.name && o.desc && o.category !== -1));
    const oids = ['OBJP'];
    const putObj = (name: string, o: any) => {
        if (o) {
            C.obj(name, o);
            oids.push(name);
        }
    };
    putObj('OBJNONAME', objs.find(o => !o.name));
    putObj('OBJNODESC', objs.find(o => o.name && !o.desc));
    putObj('OBJCERT', objs.find(o => o.certtemplate >= 0 && o.certlink >= 0));
    putObj('OBJLINK', objs.find(o => o.certtemplate === -1 && o.certlink >= 0));
    putObj('OBJWORN', objs.find(o => o.wearpos !== -1 && o.wearpos2 !== -1 && o.weight !== 0));
    putObj('OBJWORN3', objs.find(o => o.wearpos3 !== -1));
    putObj('OBJMEM', objs.find(o => o.members && !o.tradeable));
    putObj('OBJSTACK', objs.find(o => o.stackable && o.tradeable && o.cost > 1 && !o.members));
    tok('OBJCOUNT', C.ObjType.count);
    oids.push('X', 'N', 'OBJCOUNT');
    for (const name of ['OC_NAME', 'OC_CATEGORY', 'OC_DESC', 'OC_MEMBERS', 'OC_WEIGHT', 'OC_WEARPOS', 'OC_WEARPOS2', 'OC_WEARPOS3', 'OC_COST', 'OC_TRADEABLE', 'OC_DEBUGNAME', 'OC_CERT', 'OC_UNCERT', 'OC_STACKABLE']) s.add(name, 'OBJP', { setups: ANY, noalts: true, extra: oids });
    P = paramTokens(op.params, 'O');
    extra = [];
    for (const a of oids) for (const p of P) extra.push(`${a},${p}`);
    s.add('OC_PARAM', `OBJP,${P[0]}`, { setups: ANY, noalts: true, extra });
    s.write(dir, 'ts225_objconfigops_vectors.txt', [...DOC, '', 'ObjConfigOps.ts.']);
}

export function dbOps(dir: string) {
    resetHeader();
    const s = new Suite(DbOps, 'DbOps');
    const tables = C.all<any>(C.DbTableType);
    const rows = C.all<any>(C.DbRowType);
    const INDEXED = C.DbTableType.INDEXED;
    const rowsOf = (t: any) => rows.filter(r => r.tableId === t.id);
    const small = (t: any) => rowsOf(t).length > 0 && rowsOf(t).length < 40;
    const pick = (pred: (t: any, col: number) => boolean) => {
        for (const t of tables) for (let c = 0; c < t.types.length; c++) if (small(t) && pred(t, c) && rowsOf(t)[0].columnValues[c]?.length) return [t, c] as [any, number];
        return null;
    };
    const packed = (t: any, col: number, tuple = 0) => ((t.id & 0xffff) << 12) | ((col & 0x7f) << 4) | (tuple & 0xf);
    const used = new Map<number, string>();
    const useTable = (t: any, name: string) => {
        if (!used.has(t.id)) {
            used.set(t.id, name);
            C.dbtable(name, t);
            for (const r of rowsOf(t)) C.dbrow('ROW' + r.id, r);
        }
        return used.get(t.id)!;
    };
    const idx = (t: any, c: number) => (t.props[c] & INDEXED) !== 0;
    const intIdx = pick((t, c) => idx(t, c) && t.types[c].length === 1 && t.types[c][0] !== 115)!;
    const strIdx = pick((t, c) => idx(t, c) && t.types[c].length === 1 && t.types[c][0] === 115);
    const tupIdx = pick((t, c) => idx(t, c) && t.types[c].length > 1)!;
    const noIdx = pick((t, c) => !idx(t, c) && t.types.every((_: any, i: number) => !idx(t, i)))!;
    const mixed = pick((t, c) => t.types.some((x: number[]) => x.includes(115)) && t.types.some((x: number[]) => !x.includes(115)) && c === 0);
    tok('DBTABLECOUNT', C.DbTableType.count);
    tok('DBROWCOUNT', C.DbRowType.count);
    const finds: string[] = [];
    const strFinds: [string, string][] = [];
    const sels: [string, [any, number] | null][] = [['TINT', intIdx], ['TTUP', tupIdx], ['TNOIDX', noIdx], ['TMIX', mixed]];
    for (const [name, sel] of sels) {
        if (!sel) continue;
        const [t, c] = sel;
        const tn = useTable(t, name);
        const r = rowsOf(t)[0];
        const v = r.columnValues[c][0];
        tok(`${tn}_C${c}`, packed(t, c));
        if (typeof v === 'number') {
            finds.push(`${tn}_C${c},${v},1`, `${tn}_C${c},${v + 7777},1`, `${tn}_C${c},${v},0`, `${tn}_C${c},${v},3`);
            if (t.types[c].length > 1) {
                tok(`${tn}_C${c}T1`, packed(t, c, 1));
                tok(`${tn}_C${c}T2`, packed(t, c, 2));
                const v2 = r.columnValues[c][1];
                finds.push(`${tn}_C${c}T1,${v},1`, `${tn}_C${c}T2,${typeof v2 === 'number' ? v2 : 0},1`, `${tn}_C${c}T2,${v},1`);
            }
        }
    }
    if (strIdx) {
        const [t, c] = strIdx;
        const tn = useTable(t, 'TSTR');
        tok(`${tn}_C${c}`, packed(t, c));
        const v = rowsOf(t)[0].columnValues[c][0];
        strFinds.push([`${tn}_C${c},2`, v], [`${tn}_C${c},2`, 'no such value'], [`${tn}_C${c},1`, v]);
    }
    tok('PACKX', packed({ id: 60000 }, 0));
    finds.push('PACKX,1,1', 'N,1,1');
    const [it, ic] = intIdx;
    const tn = used.get(it.id)!;
    const v0 = rowsOf(it)[0].columnValues[ic][0];
    PREPS.db = (fx, arg) => {
        fx.state.dbTable = it;
        fx.state.dbRow = arg === 'mid' ? 0 : -1;
        fx.state.dbRowQuery = arg === 'empty' ? [] : arg === 'badrow' ? [C.DbRowType.count + 5] : rowsOf(it).slice(0, 3).map(r => r.id);
    };
    const preps = [[], ['db=three'], ['db=mid'], ['db=empty'], ['db=badrow']];
    for (const op of ['DB_FIND', 'DB_FIND_WITH_COUNT']) {
        s.add(op, finds[0], { setups: ANY, noalts: true, extra: finds, prep: [[], ['db=three']] });
        for (const [a, str] of strFinds) s.add(op, a, { setups: ANY, noalts: true, strs: [str] });
        s.add(op, finds[0].replace(/,1$/, ',2'), { setups: ANY, noalts: true, strs: ['x'] });
    }
    for (const op of ['DB_FIND_REFINE', 'DB_FIND_REFINE_WITH_COUNT']) {
        s.add(op, `${tn}_C${ic},${v0},1`, { setups: ANY, noalts: true, extra: [...finds, `${tn}_C${ic},${v0 + 7777},1`], prep: preps });
        for (const [a, str] of strFinds) s.add(op, a, { setups: ANY, noalts: true, strs: [str], prep: [[], ['db=three']] });
    }
    const tabs = [...new Set(used.values())];
    for (const op of ['DB_LISTALL', 'DB_LISTALL_WITH_COUNT']) s.add(op, tabs[0], { setups: ANY, noalts: true, extra: [...tabs, 'X', 'N', 'DBTABLECOUNT'], prep: [[], ['db=three']] });
    s.add('DB_FINDNEXT', '', { setups: ANY, prep: preps });
    s.add('DB_FINDBYINDEX', '0', { setups: ANY, noalts: true, extra: ['1', '2', '3', 'N', '99'], prep: preps });
    const anyRow = (t: any) => 'ROW' + rowsOf(t)[0].id;
    const rowToks = [...new Set([...used.keys()].map(id => anyRow(tables[id])))];
    s.add('DB_GETROWTABLE', rowToks[0], { setups: ANY, noalts: true, extra: [...rowToks, 'X', 'N', 'DBROWCOUNT'] });
    const gf: string[] = [];
    const gc: string[] = [];
    for (const [id, name] of used) {
        const t = tables[id];
        const own = anyRow(t);
        const other = rowToks.find(r => r !== own) ?? own;
        for (let c = 0; c < t.types.length; c++) {
            for (let tuple = 0; tuple <= Math.min(t.types[c].length + 1, 4); tuple++) {
                const tokName = `${name}_F${c}_${tuple}`;
                tok(tokName, packed(t, c, tuple));
                for (const r of [own, other]) for (const li of ['0', '1', '99', 'N', '-2', '-3']) gf.push(`${r},${tokName},${li}`);
            }
            gc.push(`${own},${name}_F${c}_0`, `${other},${name}_F${c}_0`);
        }
        tok(`${name}_FBADCOL`, packed(t, t.types.length + 3, 0));
        gf.push(`${own},${name}_FBADCOL,0`, `${other},${name}_FBADCOL,0`);
        gc.push(`${own},${name}_FBADCOL`, `${other},${name}_FBADCOL`);
        gf.push(`X,${name}_F0_0,0`, `N,${name}_F0_0,0`, `DBROWCOUNT,${name}_F0_0,0`);
        gc.push(`X,${name}_F0_0`, `N,${name}_F0_0`);
    }
    gf.push(`${rowToks[0]},PACKX,0`, `${rowToks[0]},N,0`, `X,PACKX,0`);
    gc.push(`${rowToks[0]},PACKX`, `${rowToks[0]},N`, `X,PACKX`);
    s.add('DB_GETFIELD', gf[0], { setups: ANY, noalts: true, extra: gf });
    s.add('DB_GETFIELDCOUNT', gc[0], { setups: ANY, noalts: true, extra: gc });
    s.write(dir, 'ts225_dbops_vectors.txt', [
        ...DOC,
        '',
        'DbOps.ts. prep db=three: a db_find already made on the first table, three',
        'rows found, none taken yet; db=mid: the same, one row taken; db=empty: no',
        'rows found; db=badrow: one found row id that no dbrow has.',
        'The ints of DB_FIND* / DB_FIND_REFINE* are: packed table+column+tuple, the',
        'query (absent when it is a string), 1 = int query / 2 = string query.'
    ]);
}
