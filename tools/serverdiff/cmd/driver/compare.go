package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
)

// A transcript is compared twice.
//
// STREAM: for each connection, the sequence of everything it sent and
// received, ignoring which tick a packet arrived in. This is what a client
// can observe, and it is the pass that decides "same" or "different".
//
// TICKS: the same sequences with the tick boundaries (and each tick's count of
// random draws) left in. Engine-TS writes a packet to the socket the moment it
// is generated — including packets generated between ticks, when its friend
// server answers — while goscape buffers a tick's output and applies friend
// server answers at the start of the next tick, so a difference that appears
// only in this pass is a placement difference, to be judged case by case.

type event struct {
	conn string // "A", "B", … or "" for a tick header
	text string
}

func readEvents(path string) ([]event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		if strings.HasPrefix(line, "== ") {
			out = append(out, event{text: line})
			continue
		}
		i := strings.IndexAny(line, "<>")
		if i < 0 {
			continue
		}
		out = append(out, event{conn: line[:i], text: line})
	}
	return out, sc.Err()
}

func conns(evs []event) []string {
	seen := map[string]bool{}
	for _, e := range evs {
		if e.conn != "" {
			seen[e.conn] = true
		}
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// stream renders the packets one connection received. withTicks keeps the tick
// headers between them (and drops the floating friend-server packets). The
// packets the driver sent are never part of it: the order of a sent packet
// relative to a received one means nothing when a server may write between
// ticks, and both transcripts come from the same script.
func stream(evs []event, conn string, withTicks bool) []string {
	return render(evs, conn, withTicks, withTicks)
}

// render is stream with the two choices separated: keep the tick headers,
// and drop the floating packets.
func render(evs []event, conn string, withTicks, dropFloating bool) []string {
	var out []string
	for _, e := range evs {
		if e.conn == "" {
			if withTicks {
				out = append(out, e.text)
			}
			continue
		}
		if e.conn != conn {
			continue
		}
		if !strings.HasPrefix(e.text, conn+"<") {
			continue
		}
		if dropFloating && floating(e.text) {
			continue
		}
		out = append(out, e.text)
	}
	return out
}

// floating reports what cannot be attributed to a tick.
//
// Packets that originate from the friend server: Engine-TS writes them to the
// socket when the friend server's answer arrives, between ticks
// (World.onFriendMessage -> Player.write -> socket, World.ts:1986-2030
// @3c16994c); goscape applies the answer at the start of the next tick.
//
// The end of the connection: at this pin TcpClientSocket.close() ends the
// socket from a ONE-SECOND timer (`setTimeout(() => this.socket.end(), 1000)`,
// server/tcp/TcpClientSocket.ts:17-21), so where the close falls among the
// driver's ticks is a matter of how fast the driver steps; goscape closes as
// soon as what it has written is flushed.
//
// The stream order is compared like any other packet's; only the tick they
// are attributed to is left out of the TICKS pass, since the driver cannot
// tell "end of tick N" from "between N and N+1".
func floating(line string) bool {
	for _, name := range []string{"UPDATE_IGNORELIST", "UPDATE_FRIENDLIST", "MESSAGE_PRIVATE"} {
		if strings.Contains(line, "< "+name+" ") {
			return true
		}
	}
	return strings.HasSuffix(line, "< CLOSED")
}

func writeLines(path string, lines []string) error {
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

func equalLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// compareTranscripts returns 0 when every connection's stream is identical
// AND tick placement is identical, 1 when only tick placement differs, 2 when
// a stream differs.
func compareTranscripts(pathA, pathB string, maxLines int) int {
	a, err := readEvents(pathA)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	b, err := readEvents(pathB)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	names := conns(a)
	for _, n := range conns(b) {
		if !contains(names, n) {
			names = append(names, n)
		}
	}
	rc := 0
	for _, n := range names {
		sa, sb := stream(a, n, false), stream(b, n, false)
		if equalLines(sa, sb) {
			fmt.Printf("connection %s: STREAM identical (%d packets received)\n", n, len(sa))
			ta, tb := stream(a, n, true), stream(b, n, true)
			if equalLines(ta, tb) {
				fmt.Printf("connection %s: TICKS identical\n", n)
			} else {
				fmt.Printf("connection %s: TICKS differ (same packets, different tick or different draw count):\n", n)
				showDiff(pathA+"."+n+".ticks", pathB+"."+n+".ticks", ta, tb, maxLines)
				rc = max(rc, 1)
			}
			continue
		}
		fmt.Printf("connection %s: STREAM DIFFERS (A received %d packets, B %d):\n", n, len(sa), len(sb))
		// Show the difference without the floating friend-server packets when
		// that still shows one (their tick placement is noise here); only if
		// the floating packets ARE the difference, show them.
		da, db := render(a, n, true, true), render(b, n, true, true)
		if equalLines(da, db) {
			da, db = render(a, n, true, false), render(b, n, true, false)
		}
		showDiff(pathA+"."+n+".ticks", pathB+"."+n+".ticks", da, db, maxLines)
		rc = 2
	}
	return rc
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func showDiff(fa, fb string, la, lb []string, maxLines int) {
	if err := writeLines(fa, la); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	if err := writeLines(fb, lb); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	out, _ := exec.Command("diff", "-U2", fa, fb).CombinedOutput()
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	for i, l := range lines {
		if i >= maxLines {
			fmt.Printf("  … %d more diff lines (diff -U2 %s %s)\n", len(lines)-i, fa, fb)
			break
		}
		if len(l) > 260 {
			l = l[:260] + fmt.Sprintf("… (%d chars)", len(l))
		}
		fmt.Println("  " + l)
	}
}
