// driver plays one scripted scenario against a stepped server (Engine-TS under
// tools/serverdiff/ts/diffapp.ts, or goscape under tools/serverdiff/cmd/gosrv) and writes a transcript: every
// packet the scenario sent and, tick by tick, every packet each connection
// received. Two transcripts of the same scenario are compared with
// `driver -compare a.txt b.txt`.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
	"time"
)

func main() {
	game := flag.String("game", "127.0.0.1:43594", "game server address")
	ctrl := flag.String("ctrl", "127.0.0.1:43700", "control address of the stepped server")
	protPath := flag.String("prot", "prot.json", "protocol tables dumped by ts/diffapp.ts")
	content := flag.String("content", "", "reference content directory (for pack/*.pack name lookups)")
	name := flag.String("scenario", "", "scenario to play (-list to see them)")
	out := flag.String("out", "", "transcript file (default stdout)")
	cache := flag.String("cache", "", "packed cache directory (the collision map the driver computes client routes on)")
	quit := flag.Bool("quit", false, "tell the stepped server at -ctrl to exit, and do nothing else")
	list := flag.Bool("list", false, "list scenarios")
	compare := flag.Bool("compare", false, "compare two transcripts: driver -compare a.txt b.txt")
	maxDiffs := flag.Int("max-lines", 60, "with -compare: diff lines to print per connection")
	quiet := flag.Duration("quiet", 12*time.Millisecond, "how long every connection must be silent before a tick's output is considered complete")
	settle := flag.Duration("settle", 2500*time.Millisecond, "wall-clock wait for off-tick work (login service reply, save write)")
	flag.Parse()

	if *list {
		names := make([]string, 0, len(scenarios))
		for n := range scenarios {
			// probe-* scenarios need a script pack of their own (README)
			if !strings.HasPrefix(n, "probe-") {
				names = append(names, n)
			}
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Println(n)
		}
		return
	}
	if *compare {
		if flag.NArg() != 2 {
			fmt.Fprintln(os.Stderr, "usage: driver -compare a.txt b.txt")
			os.Exit(2)
		}
		os.Exit(compareTranscripts(flag.Arg(0), flag.Arg(1), *maxDiffs))
	}

	if *quit {
		c, err := net.Dial("tcp", *ctrl)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Fprintln(c, "quit")
		_, _ = bufio.NewReader(c).ReadString('\n')
		return
	}

	run, ok := scenarios[*name]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown scenario %q\n", *name)
		os.Exit(2)
	}
	prot, err := loadProt(*protPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	w := bufio.NewWriter(os.Stdout)
	if *out != "" {
		f, err := os.Create(*out)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		defer f.Close()
		w = bufio.NewWriter(f)
	}
	defer w.Flush()

	c, err := net.Dial("tcp", *ctrl)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	h := &harness{gameAddr: *game, ctrl: c, ctrlR: bufio.NewReader(c), prot: prot, names: &names{dir: *content}, cacheDir: *cache, out: w, quiet: *quiet, settle: *settle}
	h.logf("# scenario %s", *name)
	func() {
		defer func() {
			if r := recover(); r != nil {
				h.logf("# PANIC %v", r)
				fmt.Fprintln(os.Stderr, "driver panic:", r)
			}
		}()
		run(h)
	}()
	h.refusals()
	h.quit()
}
