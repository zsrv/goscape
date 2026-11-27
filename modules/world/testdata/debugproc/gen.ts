// bun run debugproc.ts <Engine-TS checkout>
// Runs the parameter marshalling of a debugproc cheat — the loop of
// ClientCheatHandler.handle, cut out of the pinned file as text — and the
// ScriptState constructor's split of the result into int and string locals,
// also cut out as text.
import { plugin } from 'bun';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
const src = join(process.argv[2], 'src');
plugin({ name: 'engine-ts', setup(build) {
    build.onResolve({ filter: /^#\// }, args => ({ path: join(src, args.path.slice(2).replace(/\.js$/, '.ts')) }));
} });
function cut(text: string, from: string, to: string): string {
    const a = text.indexOf(from);
    const b = text.indexOf(to, a + from.length);
    if (a === -1 || b === -1) throw new Error(`cannot cut ${from} .. ${to}`);
    return text.slice(a, b);
}
const cheatSrc = readFileSync(join(src, 'network/game/client/handler/ClientCheatHandler.ts'), 'utf8');
const stateSrc = readFileSync(join(src, 'engine/script/ScriptState.ts'), 'utf8');
const head = cut(cheatSrc, "const args: string[] = cheat.toLowerCase().split(' ');", 'if (cmd === undefined');
const loop = cut(cheatSrc, 'const params = new Array(script.info.parameterTypes.length).fill(-1);', 'player.executeScript(ScriptRunner.init(script, player, null, params), false);');
const locals = cut(stateSrc, 'for (let i = 0; i < args.length; i++) {', '\n        }\n    }') + '\n';
const dir = mkdtempSync(join(tmpdir(), 'debugproc-'));
const file = join(dir, 'Lifted.ts');
const scriptVarType = (await import(join(src, 'cache/config/ScriptVarType.ts'))).default;
writeFileSync(file, `
import ScriptVarType from '${join(src, 'cache/config/ScriptVarType.ts')}';
import { CoordGrid } from '${join(src, 'engine/CoordGrid.ts')}';
import { PlayerStatMap } from '${join(src, 'engine/entity/PlayerStat.ts')}';
const names = (known: string[]) => ({ getId: (n: string) => known.indexOf(n) });
const ObjType = names(['knife', 'coins']), NpcType = names(['man']), LocType = names(['table']), SeqType = names(['walk']),
      InvType = names(['inv']), Component = names(['welcome']), SpotanimType = names(['splash']), IdkType = names(['arms']);
export function marshal(cheat: string, parameterTypes: number[]) {
    const script = { info: { parameterTypes } };
    ${head}
    ${loop}
    return params;
}
export function split(args: any[]) {
    const self: any = { intLocals: [], stringLocals: [] };
    (function (this: any) { ${locals} }).call(self);
    return self;
}
`);
const { marshal, split } = await import(file);
rmSync(dir, { recursive: true });
const T = scriptVarType;
const show = (v: any) => (v === undefined ? { undefined: true } : typeof v === 'number' && Number.isNaN(v) ? { nan: true } : v);
const cases: [string, string[]][] = [];
for (const v of [null, '', '42', '-5', '+3', '0x10', '12abc', 'abc', '1e3', '2147483647', '2147483648', '4294967301', '-2147483649', '99999999999999999999', '\t7', '0b11', '010'])
    cases.push([v === null ? '~p' : '~p ' + v, ['INT']]);
cases.push(['~p  5', ['INT', 'INT']], ['~p 5 hello 6', ['INT', 'STRING', 'INT']], ['~p attack 7', ['STAT', 'INT']], ['~p nosuchstat 7', ['STAT', 'INT']], ['~p nosuchstat 7 text', ['STAT', 'INT', 'STRING']], ['~p', ['STAT']]);
for (const c of ['~coord_0_50_50_32_32', '~setpos coord_0_50_50_32_32', '~coord0_50_50_32_32', '~coord3_50_50_32_32', '~p coord_0_50_50_32_32', '~p_0_50_50_32_32', '~coord1_50_50_32_32', '~coordx3_50_50_32_32', '~abcdef2_50_50_32_32', '~abcdef7_50_50_32_32', '~abcdef-1_50_50_32_32', '~p 0_50_50_32', '~p 0_50_50', '~p', '~abcdef1_50_50_32_x', '~abcdef1_50_x_32_32', '~abcdef1_x_50_32_32', '~abcdef1_50_50_32abc_32', '~abcdef1_0x10_50_32_32', '~ABCDEF1_50_50_32_32'])
    cases.push([c, ['COORD']]);
const out = [];
for (const [cheat, types] of cases) {
    let params: any, thrown: string | null = null, loc: any = null;
    try { params = marshal(cheat, types.map(t => T[t])); loc = split(params); } catch (e) { thrown = String(e); }
    out.push({ cheat, types, params: params?.map ? Array.from(params, show) : show(params), intLocals: loc?.intLocals.map(show), stringLocals: loc?.stringLocals.map(show), thrown });
}
console.log(JSON.stringify(out));
