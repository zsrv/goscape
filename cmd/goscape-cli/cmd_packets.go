package main

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"slices"

	"github.com/zsrv/goscape/pkg/io/protocol/game/client"
	"github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
)

// packetList is what `packets` writes. The numbers of the packets change with
// the revision, so it says which one it is of.
type packetList struct {
	Revision   int          `json:"revision"`
	FromClient []packetType `json:"fromClient"`
	FromServer []packetType `json:"fromServer"`
}

// packetType is one packet of the game protocol.
type packetType struct {
	Opcode int    `json:"opcode"`
	Name   string `json:"name"`
	// Size is the length of the payload in bytes. It is -1 where the packet
	// itself says the length in one byte, and -2 where it does in two.
	Size int `json:"size"`
}

// runPackets writes the packets of this revision's game protocol as JSON, for
// software that reads recorded ones.
func runPackets(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("packets", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "File to write to (default: standard output).")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := writeJSON(*out, stdout, packets()); err != nil {
		fmt.Fprintf(stderr, "packets: %v\n", err)
		return 1
	}
	return 0
}

// packets lists both directions in the order of their opcodes.
func packets() packetList {
	l := packetList{Revision: revision.Expected}
	for opcode, o := range client.Ops {
		if o.Name == "" {
			continue
		}
		l.FromClient = append(l.FromClient, packetType{Opcode: opcode, Name: o.Name, Size: o.PayloadSize})
	}
	for _, o := range server.AllOps() {
		l.FromServer = append(l.FromServer, packetType{Opcode: int(o.Op.Opcode), Name: o.Name, Size: o.Op.PayloadSize})
	}
	slices.SortFunc(l.FromServer, func(a, b packetType) int { return cmp.Compare(a.Opcode, b.Opcode) })
	return l
}
