package main

// What differs from branch to branch: the pin this branch ports.
const (
	// refEnv names the environment variable that holds the reference
	// `engine` directory at this branch's pin (Engine-TS 9aadcec4, with
	// the content checkout beside it as ../content).
	refEnv = "GOSCAPE_REF244_DIR"
	// defaultFixture is the committed fixture, from the module root.
	defaultFixture = "pkg/pack/compiler/testdata/vectors244"
)
