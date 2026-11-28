// gosrv runs the goscape server for the whole-server diff: the ordinary
// application (cmd/goscape/app) with three seams filled in — the tick loop is
// stepped by the control connection (world.Config.TickClock), every random
// number comes from a seeded mulberry32 stream (pkg/util/random.SetSource),
// the same stream the Engine-TS side is given as Math.random, and the one
// choice Engine-TS makes inside its path finder wasm (the step off a target's
// own tile) comes from a replica of that wasm's generator keyed with the
// bytes ts/diffapp.ts hands the wasm (pkg/util/random.SetCardinalSource).
//
// Control protocol (one text line per command):
//
//	tick   -> "ok <tick just run> <total random draws so far> <total steps off a target's tile so far>"
//	draws  -> "ok <total random draws so far>"
//	quit   -> process exits
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"go.yaml.in/yaml/v2"

	"github.com/zsrv/goscape/cmd/goscape/app"
	"github.com/zsrv/goscape/pkg/util/log"
	"github.com/zsrv/goscape/pkg/util/random"
)

// steps counts the choices made through random.Cardinal: the steps off a
// target's own tile.
var steps atomic.Uint64

// stepClock is the world.TickClock: one tick per value received on step.
type stepClock struct {
	step chan struct{}
	ran  chan int
}

func (c *stepClock) Wait(quit <-chan struct{}) bool {
	select {
	case <-c.step:
		return true
	case <-quit:
		return false
	}
}

func (c *stepClock) Ran(tick int) { c.ran <- tick }

func main() {
	fs := flag.NewFlagSet("gosrv", flag.ExitOnError)
	configFile := fs.String("config", "", "goscape yaml config")
	ctrlAddr := fs.String("ctrl", "127.0.0.1:43701", "control listen address")
	seed := fs.Uint("seed", 12345, "mulberry32 seed")
	traceFile := fs.String("trace", "", "append \"<draw index> <call site>\" for every random draw to this file (slow)")
	traceMax := fs.Int("trace-max", 200000, "stop tracing after this many draws")
	_ = fs.Parse(os.Args[1:])

	cfg := &app.Config{}
	cfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	buf, err := os.ReadFile(*configFile)
	if err != nil {
		fatal(err)
	}
	if err := yaml.UnmarshalStrict(buf, cfg); err != nil {
		fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		fatal(err)
	}

	clock := &stepClock{step: make(chan struct{}), ran: make(chan int)}
	cfg.World.TickClock = clock

	logger, err := log.NewLogger(slog.Level(cfg.LogLevel), cfg.LogFormat, os.Stdout, log.WithSourceFormat(cfg.LogSource))
	if err != nil {
		fatal(err)
	}
	g, err := app.New(logger, *cfg)
	if err != nil {
		fatal(err)
	}

	// Installed after the world is built (maps, npc spawns) and before it
	// runs, so the stream starts at draw 0 with the first tick — as on the
	// Engine-TS side, which restarts its stream after World.start().
	next := random.Mulberry32(uint32(*seed))
	if *traceFile != "" {
		next = traced(next, *traceFile, *traceMax)
	}
	random.SetSource(next)
	// The key material of the wasm's thread_rng: a second mulberry32 stream,
	// seeded seed ^ 0x9e3779b9, one byte per number (its top eight bits) —
	// byte for byte what ts/diffapp.ts answers the wasm's getRandomValues
	// requests with.
	keys := random.Mulberry32(uint32(*seed) ^ 0x9e3779b9)
	cardinal := random.ThreadRngCardinal(func(key *[32]byte) {
		for i := range key {
			key[i] = byte(keys() * 256)
		}
	})
	random.SetCardinalSource(func() int {
		steps.Add(1)
		return cardinal()
	})

	ln, err := net.Listen("tcp", *ctrlAddr)
	if err != nil {
		fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(conn, clock)
		}
	}()
	fmt.Printf("DIFF ready ctrl=%s seed=%d\n", *ctrlAddr, *seed)

	if err := g.Run(); err != nil {
		fatal(err)
	}
}

func serve(conn net.Conn, clock *stepClock) {
	defer conn.Close()
	sc := bufio.NewScanner(conn)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "dbg ") {
			// the Engine-TS side evaluates this as JavaScript; nothing here
			fmt.Fprintln(conn, "ok n/a")
			continue
		}
		switch line {
		case "tick":
			// let bytes that are already in the kernel reach the client
			// input buffers before the tick reads them.
			time.Sleep(3 * time.Millisecond)
			clock.step <- struct{}{}
			tick := <-clock.ran
			fmt.Fprintf(conn, "ok %d %d %d\n", tick, random.Draws(), steps.Load())
		case "draws":
			fmt.Fprintf(conn, "ok %d\n", random.Draws())
		case "quit":
			fmt.Fprintln(conn, "ok")
			os.Exit(0)
		default:
			fmt.Fprintln(conn, "err unknown command")
		}
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "gosrv:", err)
	os.Exit(1)
}

// traced wraps next so that each draw is logged with the engine function that
// asked for it (the first frame outside pkg/util/random).
func traced(next func() float64, path string, limit int) func() float64 {
	f, err := os.Create(path)
	if err != nil {
		fatal(err)
	}
	w := bufio.NewWriter(f)
	n := 0
	pcs := make([]uintptr, 12)
	return func() float64 {
		if n < limit {
			got := runtime.Callers(2, pcs)
			frames := runtime.CallersFrames(pcs[:got])
			site := "?"
			for {
				fr, more := frames.Next()
				if !strings.Contains(fr.Function, "pkg/util/random.") && !strings.Contains(fr.Function, "main.traced") {
					site = fmt.Sprintf("%s:%d", fr.Function[strings.LastIndex(fr.Function, "/")+1:], fr.Line)
					break
				}
				if !more {
					break
				}
			}
			fmt.Fprintf(w, "%d %s\n", n, site)
			w.Flush()
		}
		n++
		return next()
	}
}
