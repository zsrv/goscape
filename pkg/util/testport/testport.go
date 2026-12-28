// Package testport finds ports for tests that have to name one before they
// listen on it.
package testport

import (
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
	"testing"
)

// The system takes the port of an outgoing connection from a range that
// begins at 32768 on Linux and at 49152 elsewhere. One from below it is still
// free a moment later. One from inside, which is what listening on port 0
// gives, may by then belong to a connection to the database.
const lowest, below = 20000, 32000

var (
	mu    sync.Mutex
	given = map[int]bool{}
)

// Free returns a port of 127.0.0.1 that nothing listens on. The same test
// binary is not given one twice. A test that can hand over a listener, or be
// told which port port 0 became, should do that instead.
func Free(t testing.TB) int {
	t.Helper()
	mu.Lock()
	defer mu.Unlock()
	for range 100 {
		port := lowest + rand.IntN(below-lowest)
		if given[port] {
			continue
		}
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			continue
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		given[port] = true
		return port
	}
	t.Fatal("no free port in 100 tries")
	return 0
}
