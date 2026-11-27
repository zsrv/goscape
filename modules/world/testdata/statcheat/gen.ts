// bun run statcheat.ts <Engine-TS checkout>
// Runs the ::setstat and ::advancestat arms of ClientCheatHandler.handle,
// cut out of the pinned file as text, against Player.setLevel / addXp /
// getCombatLevel / getExpByLevel / getLevelByExp, also cut out as text.
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const root = process.argv[2];
const src = join(root, 'src');
const playerSrc = readFileSync(join(src, 'engine/entity/Player.ts'), 'utf8');
const cheatSrc = readFileSync(join(src, 'network/game/client/handler/ClientCheatHandler.ts'), 'utf8');

function cut(text: string, from: string, to: string): string {
    const a = text.indexOf(from);
    const b = text.indexOf(to, a + from.length);
    if (a === -1 || b === -1) throw new Error(`cannot cut ${from} .. ${to}`);
    return text.slice(a, b);
}
const table = cut(playerSrc, 'const levelExperience = new Int32Array(99);', 'export default class Player');
const getCombatLevel = cut(playerSrc, '    getCombatLevel() {', '    generateAppearance(): Uint8Array {');
const addXp = cut(playerSrc, '    addXp(stat: number, xp: number, allowMulti: boolean = true) {', '    changeStat(stat: number) {');
const setLevel = cut(playerSrc, '    setLevel(stat: number, level: number) {', '    buildAppearance(inv: number): void {');
const arms = cut(cheatSrc, "} else if (cmd === 'setstat') {", "} else if (cmd === 'minme') {");

const dir = mkdtempSync(join(tmpdir(), 'statcheat-'));
const file = join(dir, 'Lifted.ts');
writeFileSync(file, `
import { PlayerStat, PlayerStatMap, PlayerStatEnabled, PlayerStatFree, PlayerStatNameMap } from '${join(src, 'engine/entity/PlayerStat.ts')}';
const Environment = { node: { xpRate: 1 }, NODE_XPRATE: 1 };
const LoggerEventType = { ADVENTURE: 0 };
const InvType = { WORN: 0 }; // 244/245.2: buildAppearance(InvType.WORN)
const ServerTriggerType = { ADVANCESTAT: 1, CHANGESTAT: 2 };
const PlayerQueueType = { ENGINE: 0 };
const ScriptProvider = { getByTriggerSpecific: () => null, getByTrigger: () => null };
${table}
export class Player {
    stats: Int32Array = new Int32Array(21);
    levels: Uint8Array = new Uint8Array(21);
    baseLevels = new Uint8Array(21);
    combatLevel = 3;
    appearanceInv = 0;
    events: string[] = [];
    buildAppearance(_inv: number) { this.events.push('buildAppearance'); }
    changeStat(stat: number) { this.events.push('changeStat ' + stat); }
    addSessionLog(_t: number, m: string) { this.events.push('log ' + m); }
    enqueueScript() { this.events.push('enqueue'); }
${getCombatLevel}
${addXp}
${setLevel}
}
export function handle(cmd: string, args: string[], player: Player): boolean {
    if (false) {
    ${arms}
    }
    return true;
}
export { PlayerStat, PlayerStatMap };
`);
const { Player, handle, PlayerStatMap } = await import(file);
rmSync(dir, { recursive: true });

const levels = [undefined, '', 'abc', '-5', '0', '1', '2', '50', '99', '100', '101', '150', '0x10', '12abc', '1e3', '99999999999', '\t7', '+3'];
const out: any[] = [];
for (const cmd of ['setstat', 'advancestat']) {
    for (const statName of ['attack', 'hitpoints', 'cooking']) {
        for (const level of levels) {
            const args = level === undefined ? [statName] : [statName, level];
            const player = new Player();
            // a player with every stat at 40 (xp of level 40), current level 35 in the stat under test
            const stat = PlayerStatMap.get(statName.toUpperCase());
            player.baseLevels.fill(40);
            player.levels.fill(40);
            player.stats.fill(373440);
            player.levels[stat] = 35;
            player.combatLevel = player.getCombatLevel();
            const before = player.combatLevel;
            let handled: boolean | null = null;
            let thrown: string | null = null;
            try {
                handled = handle(cmd, args, player);
            } catch (e) {
                thrown = String(e);
            }
            out.push({ cheat: [cmd, ...args].join(' '), handled, thrown, xp: player.stats[stat], base: player.baseLevels[stat], level: player.levels[stat], combatBefore: before, combat: player.combatLevel, events: player.events });
        }
    }
}
console.log(JSON.stringify(out, null, 1));
