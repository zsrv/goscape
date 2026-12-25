// Loaded (node --import) in front of the reference's packer, and so in front of
// the compiler too, which is a child process started with the same arguments.
//
// Three commands lose their entry in the compiler's pointer table
// (ScriptOpcodePointers.ts), so that zz_error.rs2 can call them with nothing
// bound and the RUNTIME's answer can be seen. The reference's compiler refuses
// such a script ("Attempt to access uninitialized pointer").
//
// Used from a work directory's ts/ by probe/build.sh.
const { ScriptOpcode } = await import('#/engine/script/ScriptOpcode.js');
const { default: pointers } = await import('#/engine/script/ScriptOpcodePointers.js');
for (const op of [ScriptOpcode.LAST_SLOT, ScriptOpcode.NPC_SAY, ScriptOpcode.MES]) delete (pointers as any)[op];

export {};
