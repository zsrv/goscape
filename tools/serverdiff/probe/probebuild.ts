// The reference's tools/pack/Build.ts with a relaxed pointer checker in the
// compiler (ScriptOpcodePointers.ts; the content's own scripts satisfy the
// strict one, so their code is the same). First, npc_delay no longer
// marks the protected player pointers corrupted, so that zz_probe_npc.rs2 —
// scripts that use protected access after npc_delay — compiles and the
// RUNTIME's answer to it can be seen. The reference compiler refuses such a
// script: "Attempt to access corrupted pointer [ 'p_active_player' ]". Second,
// the commands zz_probe_error.rs2 calls without their pointer no longer
// require it, and p_delay no longer corrupts the find_* iterators.
//
// Run from a work directory's ts/ (README, "Probing with scripts of your
// own"): bun run probebuild.ts
import { ScriptOpcode } from '#/engine/script/ScriptOpcode.js';
import ScriptOpcodePointers from '#/engine/script/ScriptOpcodePointers.js';

const npcDelay: any = ScriptOpcodePointers[ScriptOpcode.NPC_DELAY];
npcDelay.corrupt = npcDelay.corrupt.filter((p: string) => p !== 'p_active_player' && p !== 'p_active_player2');

for (const op of [ScriptOpcode.NPC_NAME, ScriptOpcode.MES, ScriptOpcode.P_DELAY, ScriptOpcode.LOC_COORD, ScriptOpcode.OBJ_COORD, ScriptOpcode.LAST_ITEM, ScriptOpcode.DB_FINDNEXT]) {
    const entry: any = ScriptOpcodePointers[op];
    delete entry.require;
    delete entry.require2;
}
const pDelay: any = ScriptOpcodePointers[ScriptOpcode.P_DELAY];
pDelay.corrupt = pDelay.corrupt.filter((p: string) => !p.startsWith('find_'));

const { packAll } = await import('#tools/pack/PackAll.js');
console.time('pack');
await packAll();
console.timeEnd('pack');
