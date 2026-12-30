package pack

import (
	"fmt"
	"strings"
)

// multiConfig is what the lines `multivar` and `multiloc` of a loc, or
// `multinpc` of an npc, come to: another type to be shown for each value of a
// varbit or a varp of the player's. New for locs in 289; for npcs, and with
// varps, in 291. TS has it twice, in codecs/{loc,npc}.ts @4da090de.
type multiConfig struct {
	varbit, varp int
	types        []int // by the value; 65535 for one without a line
}

func newMultiConfig() multiConfig { return multiConfig{varbit: -1, varp: -1} }

// setVar is `multivar=<varbit or varp>`. A name that is both is written as
// both, and then the varbit counts.
func (m *multiConfig) setVar(name string, varbitPack, varpPack *PackFile) error {
	m.varbit, m.varp = varbitPack.GetByName(name), varpPack.GetByName(name)
	if m.varbit == -1 && m.varp == -1 {
		return fmt.Errorf("unknown multivar: %s", name)
	}
	return nil
}

// add is `multiloc=<value>,<loc>`, or the same for an npc; key says which.
func (m *multiConfig) add(key, value string, types *PackFile) error {
	index, name, _ := strings.Cut(value, ",")
	name, _, _ = strings.Cut(name, ",")
	id := types.GetByName(name)
	if id == -1 {
		return fmt.Errorf("unknown %s: %s", key, name)
	}
	if idx, ok := keyIndex(index); ok {
		for len(m.types) <= idx {
			m.types = append(m.types, 0xffff)
		}
		m.types[idx] = id
	}
	return nil
}

// write puts it into the client's config, if there is any. The count is the
// last index, not the number of entries.
func (m *multiConfig) write(client *PackedData, code uint8) {
	if len(m.types) == 0 {
		return
	}
	client.P1(code)
	client.P2(uint16(m.varbit))
	client.P2(uint16(m.varp))
	client.P1(uint8(len(m.types) - 1))
	for _, id := range m.types {
		client.P2(uint16(id))
	}
}
