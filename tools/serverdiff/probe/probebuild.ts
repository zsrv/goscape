// The script step of the reference's tools/pack/PackAll.ts, alone: give the
// new scripts their ids (revalidatePack) and compile all scripts into
// data/pack/server/script.dat. Nothing but scripts is added by the probes, so
// the rest of the pack stays the reference's own.
//
// ONE difference: three commands lose their entry in the compiler's pointer
// table (ScriptOpcodePointers.ts), so that zz_error.rs2 can call them with
// nothing bound and the RUNTIME's answer can be seen. The reference's compiler
// refuses such a script ("Attempt to access uninitialized pointer").
//
// Run from a work directory's ts/ by probe/build.sh.
import { revalidatePack } from '#tools/pack/PackFile.js';
import { runServerCompiler } from '#tools/pack/Compiler.js';

const { ScriptOpcode } = await import('#/engine/script/ScriptOpcode.js');
const { default: pointers } = await import('#/engine/script/ScriptOpcodePointers.js');
for (const op of [ScriptOpcode.LAST_SLOT, ScriptOpcode.NPC_SAY, ScriptOpcode.MES]) delete (pointers as any)[op];

await revalidatePack();
runServerCompiler();
process.exit(0);
