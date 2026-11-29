// The reference's tools/pack/Build.ts with ONE change: npc_delay no longer
// marks the protected player pointers corrupted for the compiler's pointer
// checker (ScriptOpcodePointers.ts), so that zz_probe_npc.rs2 — scripts that
// use protected access after npc_delay — compiles and the RUNTIME's answer
// to it can be seen. The reference compiler refuses such a script:
// "Attempt to access corrupted pointer [ 'p_active_player' ]".
//
// Run from a work directory's ts/ (README, "Probing with scripts of your
// own"): bun run probebuild.ts
import { ScriptOpcode } from '#/engine/script/ScriptOpcode.js';
import ScriptOpcodePointers from '#/engine/script/ScriptOpcodePointers.js';

const npcDelay: any = ScriptOpcodePointers[ScriptOpcode.NPC_DELAY];
npcDelay.corrupt = npcDelay.corrupt.filter((p: string) => p !== 'p_active_player' && p !== 'p_active_player2');

const { packAll } = await import('#tools/pack/PackAll.js');
console.time('pack');
await packAll();
console.timeEnd('pack');
