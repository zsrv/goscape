// The reference's packer (tools/pack/Build.ts), kept alive until it is done.
//
// It compiles the scripts in a child process and waits for the child's "close"
// at the end. Under node 26 nothing may be left by then that keeps the parent
// running, and it ends early ("Detected unsettled top-level await", exit
// status 13) with the pack half written; with probepointers.ts loaded in front
// that is what happens nearly every time.
//
// Used from a work directory's ts/ by probe/build.sh.
const running = setInterval(() => {}, 1000);
await import('#tools/pack/Build.js');
clearInterval(running);

export {};
