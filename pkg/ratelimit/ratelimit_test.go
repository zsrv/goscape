package ratelimit

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestLimiter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := New()
		use := func(key string, want bool) {
			t.Helper()
			if got := l.Allow(key, 3, time.Minute); got != want {
				t.Errorf("%.10s: %v, want %v", key, got, want)
			}
		}
		for range 3 {
			use("k", true)
		}
		use("k", false)
		use("other", true)
		l.Forget("k")
		for range 3 {
			use("k", true)
		}
		time.Sleep(time.Minute - time.Nanosecond)
		use("k", false)
		time.Sleep(time.Nanosecond)
		use("k", true)

		long := strings.Repeat("x", 10_000)
		for range 3 {
			use(long, true)
			use(long+"y", true)
		}
		use(long, false)
		l.Forget(long)
		use(long, true)
		use(long+"y", false)
		for k := range l.windows {
			if len(k) > maxKey {
				t.Errorf("a key of %d bytes is kept", len(k))
			}
		}
	})
}

// Windows that are over go, and however many keys there are at once, only so
// many are counted.
func TestLimiter_Bounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := New()
		for i := range 1000 {
			l.Allow(fmt.Sprint("a", i), 1, time.Second)
		}
		l.Allow("longer", 1, time.Hour)
		time.Sleep(sweepEvery + 1)
		if l.Allow("longer", 1, time.Hour) {
			t.Error("a window that is not over was given up")
		}
		if n := len(l.windows); n != 1 {
			t.Errorf("%d windows are left, want 1", n)
		}
		for i := range maxWindows + 1000 {
			if !l.Allow(fmt.Sprint("b", i), 1, time.Hour) {
				t.Fatal("somebody new was refused")
			}
		}
		if n := len(l.windows); n != maxWindows {
			t.Errorf("%d windows, want %d", n, maxWindows)
		}
	})
}

// BenchmarkLimiter is what a call costs in a flood of keys.
func BenchmarkLimiter(b *testing.B) {
	for _, n := range []int{1_000, maxWindows} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			l := New()
			for i := range n {
				l.Allow(fmt.Sprint("x", i), 1, time.Hour)
			}
			keys := make([]string, 4096)
			for i := range keys {
				keys[i] = fmt.Sprint("y", i)
			}
			i := 0
			for b.Loop() {
				l.Allow(keys[i%len(keys)], 1, time.Hour)
				i++
			}
		})
	}
}
