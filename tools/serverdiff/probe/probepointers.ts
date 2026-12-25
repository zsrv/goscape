// Loaded (node --import) in front of the reference's packer, and so in front of
// the compiler too, which is a child process started with the same arguments.
//
// The commands zz_error.rs2 and zz_probe_error.rs2 call with nothing bound lose
// their entry in the compiler's pointer table (ScriptOpcodePointers.ts), so that
// the RUNTIME's answer can be seen; world_delay, npc_delay and p_delay no longer
// take protected access away (zz_probe.rs2 and zz_probe_npc.rs2 go on after
// them). The reference's compiler refuses such scripts
// ("Attempt to access uninitialized pointer").
//
// Used from a work directory's ts/ by probe/build.sh.
const { ScriptOpcode } = await import('#/engine/script/ScriptOpcode.js');
const { default: pointers } = await import('#/engine/script/ScriptOpcodePointers.js');
const O: any = ScriptOpcode;
const P: any = pointers;
for (const op of [O.WORLD_DELAY, O.NPC_DELAY, O.P_DELAY]) if (P[op]) P[op] = { ...P[op], corrupt: undefined, corrupt2: undefined };
P[O.P_DELAY] = { ...P[O.P_DELAY], require: undefined, require2: undefined };
for (const op of ['LAST_SLOT', 'LAST_ITEM', 'NPC_SAY', 'NPC_NAME', 'NPC_COORD', 'NPC_QUEUE', 'NPC_WALKTRIGGER', 'NPC_CHANGETYPE', 'LOC_COORD', 'OBJ_COORD', 'MES', 'DB_FINDNEXT', 'SPLIT_GET']) delete P[O[op]];

export {};
