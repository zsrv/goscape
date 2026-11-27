// Config dumps: each helper declares a "#cfg" line with the fields of one
// config entry that some command handler reads.
import ObjType from '#/cache/config/ObjType.js';
import NpcType from '#/cache/config/NpcType.js';
import LocType from '#/cache/config/LocType.js';
import ParamType from '#/cache/config/ParamType.js';
import EnumType from '#/cache/config/EnumType.js';
import StructType from '#/cache/config/StructType.js';
import DbTableType from '#/cache/config/DbTableType.js';
import DbRowType from '#/cache/config/DbRowType.js';
import SeqType from '#/cache/config/SeqType.js';
import SpotanimType from '#/cache/config/SpotanimType.js';
import IdkType from '#/cache/config/IdkType.js';
import HuntType from '#/cache/config/HuntType.js';
import InvType from '#/cache/config/InvType.js';
import CategoryType from '#/cache/config/CategoryType.js';
import MesanimType from '#/cache/config/MesanimType.js';
import FontType from '#/cache/config/FontType.js';
import VarPlayerType from '#/cache/config/VarPlayerType.js';
import VarNpcType from '#/cache/config/VarNpcType.js';
import VarSharedType from '#/cache/config/VarSharedType.js';
import { cfg, tok } from './harness.mts';

export { ObjType, NpcType, LocType, ParamType, EnumType, StructType, DbTableType, DbRowType, SeqType, SpotanimType, IdkType, HuntType, InvType, CategoryType, MesanimType, FontType, VarPlayerType, VarNpcType, VarSharedType };

const params = (p: Map<number, number | string> | null) => (p ? [...p].map(([k, v]) => [k, v]) : null);

export function obj(token: string, o: any) {
    tok(token, o.id);
    cfg('obj', {
        id: o.id, name: o.name, debugname: o.debugname, desc: o.desc, category: o.category, members: o.members, weight: o.weight,
        wearpos: o.wearpos, wearpos2: o.wearpos2, wearpos3: o.wearpos3, cost: o.cost, tradeable: o.tradeable, stackable: o.stackable,
        certtemplate: o.certtemplate, certlink: o.certlink, dummyitem: o.dummyitem, op: o.op, params: params(o.params)
    });
    return o;
}
export function npc(token: string, n: any) {
    tok(token, n.id);
    cfg('npc', {
        id: n.id, name: n.name, debugname: n.debugname, desc: n.desc, category: n.category, size: n.size, vislevel: n.vislevel, op: n.op,
        attackrange: n.attackrange, respawnrate: n.respawnrate, blockwalk: n.blockwalk, stats: Array.from(n.stats), params: params(n.params)
    });
    return n;
}
export function loc(token: string, l: any) {
    tok(token, l.id);
    cfg('loc', { id: l.id, name: l.name, debugname: l.debugname, desc: l.desc, category: l.category, width: l.width, length: l.length, op: l.op, active: l.active, params: params(l.params) });
    return l;
}
export function param(token: string, p: any) {
    tok(token, p.id);
    cfg('param', { id: p.id, debugname: p.debugname, type: p.type, defaultInt: p.defaultInt, defaultString: p.defaultString });
    return p;
}
export function enumType(token: string, e: any) {
    tok(token, e.id);
    cfg('enum', { id: e.id, debugname: e.debugname, inputtype: e.inputtype, outputtype: e.outputtype, defaultInt: e.defaultInt, defaultString: e.defaultString, values: [...e.values] });
    return e;
}
export function struct(token: string, s: any) {
    tok(token, s.id);
    cfg('struct', { id: s.id, debugname: s.debugname, params: params(s.params) });
    return s;
}
export function dbtable(token: string, t: any) {
    tok(token, t.id);
    cfg('dbtable', { id: t.id, debugname: t.debugname, types: t.types, defaultValues: t.defaultValues, columnNames: t.columnNames, props: Array.from(t.props) });
    return t;
}
export function dbrow(token: string, r: any) {
    tok(token, r.id);
    cfg('dbrow', { id: r.id, debugname: r.debugname, tableId: r.tableId, types: r.types, columnValues: r.columnValues });
    return r;
}
export function seq(token: string, s: any) {
    tok(token, s.id);
    cfg('seq', { id: s.id, debugname: s.debugname, duration: s.duration });
    return s;
}
export function spotanim(token: string, s: any) {
    tok(token, s.id);
    cfg('spotanim', { id: s.id, debugname: s.debugname });
    return s;
}
export function idk(token: string, s: any) {
    tok(token, s.id);
    cfg('idk', { id: s.id, debugname: s.debugname, type: s.type });
    return s;
}
export function hunt(token: string, s: any) {
    tok(token, s.id);
    cfg('hunt', { id: s.id, debugname: s.debugname });
    return s;
}
export function inv(token: string, s: any) {
    tok(token, s.id);
    cfg('inv', { id: s.id, debugname: s.debugname, scope: s.scope, size: s.size, stackall: s.stackall, protect: s.protect, runweight: s.runweight, dummyinv: s.dummyinv });
    return s;
}
export function category(token: string, id: number) {
    tok(token, id);
    cfg('category', { id });
}
export function mesanim(token: string, s: any) {
    tok(token, s.id);
    cfg('mesanim', { id: s.id, debugname: s.debugname, len: Array.from(s.len) });
    return s;
}
export function font(token: string, id: number) {
    const f: any = FontType.get(id);
    tok(token, id);
    // REVISION-SPECIFIC (e1dea19f): the advance by character code is drawWidth
    // (FontType.ts:45, :119); charAdvance is indexed by glyph slot at this pin.
    cfg('font', { id, advance: Array.from(f.drawWidth) });
    return f;
}
export function varp(token: string, v: any) {
    tok(token, v.id);
    cfg('varp', { id: v.id, debugname: v.debugname, type: v.type, protect: v.protect, scope: v.scope, transmit: v.transmit });
    return v;
}
export function varn(token: string, v: any) {
    tok(token, v.id);
    cfg('varn', { id: v.id, debugname: v.debugname, type: v.type });
    return v;
}
export function vars(token: string, v: any) {
    tok(token, v.id);
    cfg('vars', { id: v.id, debugname: v.debugname, type: v.type });
    return v;
}
/** all configs of a static `configs`/get+count table */
export function all<T>(type: any): T[] {
    const out: T[] = [];
    for (let i = 0; i < type.count; i++) out.push(type.get(i));
    return out;
}

/**
 * REVISION-SPECIFIC (e1dea19f): every npc of the 225 content has a name, and none is
 * named with the empty string — the two cases that tell `name ?? debugname`
 * (NpcConfigOps.ts:12) and `name ?? 'null'` (NpcOps.ts:271) from `||`. One npc of
 * each kind is appended to the table; they are dumped as "#cfg npc" lines like the
 * real ones, and the Go test builds them from those.
 */
export function synthNpcs() {
    const NT: any = NpcType;
    const add = (debugname: string, name: string | null) => {
        if (NT.configs.some((c: any) => c.name === name)) return;
        const n = new NT(NT.configs.length);
        n.debugname = debugname;
        n.name = name;
        NT.configs.push(n);
        NT.configNames.set(debugname, n.id);
    };
    add('gen_npc_emptyname', '');
    add('gen_npc_noname', null);
}
