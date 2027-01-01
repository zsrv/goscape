package flagext

import (
	"flag"
)

type ignoredFlag struct {
	name string
}

func (ignoredFlag) String() string {
	return "ignored"
}

func (d ignoredFlag) Set(string) error {
	return nil
}

// IgnoredFlag ignores the set value, without any warning.
func IgnoredFlag(f *flag.FlagSet, name, message string) {
	f.Var(ignoredFlag{name}, name, message)
}

// ignoredBoolFlag is an ignored flag that needs no value.
type ignoredBoolFlag struct{ ignoredFlag }

func (ignoredBoolFlag) IsBoolFlag() bool { return true }

// IgnoredBoolFlag is IgnoredFlag for a flag that may come without a value.
func IgnoredBoolFlag(f *flag.FlagSet, name, message string) {
	f.Var(ignoredBoolFlag{ignoredFlag{name}}, name, message)
}
