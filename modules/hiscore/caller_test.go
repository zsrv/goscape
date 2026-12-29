package hiscore

import (
	"testing"
	"time"
)

func TestBackstop_AllowsUnderLimitThenBlocks(t *testing.T) {
	b := newBackstop(3)
	now := testClock

	for i := range 3 {
		if !b.allow("k", now) {
			t.Fatalf("request %d: blocked under the limit", i+1)
		}
	}
	if b.allow("k", now) {
		t.Error("request 4: allowed above the limit of 3")
	}
}

func TestBackstop_WindowRolls(t *testing.T) {
	b := newBackstop(1)
	if !b.allow("k", testClock) {
		t.Fatal("first request blocked")
	}
	if b.allow("k", testClock.Add(30*time.Second)) {
		t.Error("second request inside the window was allowed")
	}
	if !b.allow("k", testClock.Add(61*time.Second)) {
		t.Error("request after the window rolled was blocked")
	}
}

func TestBackstop_KeysAreIndependent(t *testing.T) {
	b := newBackstop(1)
	if !b.allow("a", testClock) || !b.allow("b", testClock) {
		t.Error("distinct keys must not share a budget")
	}
}

func TestBackstop_ZeroDisables(t *testing.T) {
	b := newBackstop(0)
	for i := range 1000 {
		if !b.allow("k", testClock) {
			t.Fatalf("request %d blocked, but rate 0 disables the limiter", i)
		}
	}
}
