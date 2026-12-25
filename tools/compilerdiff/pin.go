package main

// The pin this branch ports, and how its reference is run.
const (
	// pinName is the client revision of the branch.
	pinName = "245.2"
	// refEnv names the environment variable that holds the reference
	// `engine` directory (the Engine-TS checkout at the pin, node_modules
	// installed, content packed into data/pack; the content checkout it was
	// packed from beside it as ../content).
	refEnv = "GOSCAPE_REF245_DIR"
	// fixtureDir is the committed fixture, relative to the repository root.
	fixtureDir = "pkg/pack/compiler/testdata/literals245"
)

// refRuntime is the command that runs a TypeScript file in the reference
// checkout: the runtime the pin's Engine-TS is developed on.
var refRuntime = []string{"node", "--import", "tsx"}
