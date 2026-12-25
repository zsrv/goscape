// What a debugproc's STAT parameter that names no stat becomes
// (ClientCheatHandler.ts:66-148 @aade159f): the parameter arms for STRING,
// INT and STAT copied from the handler, on the reference's own PlayerStatMap,
// handed to the reference's own ScriptState constructor — which is what
// decides where each argument lands.
//
//   cd $SERVERDIFF_WORK/ts && node --import tsx lift/debugprocstat.ts
//
// The output is the expected values of goscape's
// TestMarshalDebugprocArgs_Stat_Miss_IsNoInt (modules/world).
await import('#/engine/World.js'); // first: the engine's modules import each other through it
const { default: ScriptState } = await import('#/engine/script/ScriptState.js');
const { default: ScriptVarType } = await import('#/cache/config/ScriptVarType.js');
const { PlayerStatMap } = await import('#/engine/entity/PlayerStat.js');

function marshal(types: number[], cheat: string) {
    const args = cheat.toLowerCase().split(' ');
    args.shift();
    const params = new Array(types.length).fill(-1);
    for (let i = 0; i < types.length; i++) {
        switch (types[i]) {
            case ScriptVarType.STRING: {
                const value = args.shift();
                params[i] = value ?? '';
                break;
            }
            case ScriptVarType.INT: {
                const value = args.shift();
                params[i] = parseInt(value ?? '0', 10) | 0;
                break;
            }
            case ScriptVarType.STAT: {
                const name = args.shift() ?? '';
                params[i] = PlayerStatMap.get(name.toUpperCase());
                break;
            }
        }
    }
    const state = new ScriptState({ info: { lookupKey: -1 } } as any, params);
    return `params ${JSON.stringify(params, (_k, v) => (v === undefined ? '<undefined>' : v))} -> intLocals ${JSON.stringify(state.intLocals)} stringLocals ${JSON.stringify(state.stringLocals, (_k, v) => (v === undefined ? '<undefined>' : v))}`;
}

const S = ScriptVarType.STAT, I = ScriptVarType.INT, T = ScriptVarType.STRING;
for (const [types, cheat] of [
    [[S], '~t attack'],
    [[S], '~t unknown'],
    [[S], '~t'],
    [[S, I], '~t unknown 500'],
    [[S, I, I], '~t unknown 1 50'],
    [[I, S, I], '~t 7 unknown 9'],
    [[T, S, T, I], '~t first unknown second 3'],
    [[S, S, I], '~t unknown strength 4']
] as [number[], string][]) {
    console.log(`${JSON.stringify(types.map(t => (t === S ? 'stat' : t === I ? 'int' : 'string')))} ${JSON.stringify(cheat)}: ${marshal(types, cheat)}`);
}
process.exit(0);
