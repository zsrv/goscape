package friends

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zsrv/goscape/pkg/friendspb"
)

func kick(name uint64) *friendspb.WorldEvent {
	return &friendspb.WorldEvent{Event: &friendspb.WorldEvent_Kick{Kick: &friendspb.KickEvent{Username37: name}}}
}

func TestWorldSubscriptions(t *testing.T) {
	s := newWorldSubscriptions(noopLogger())
	ctx := t.Context()
	if s.send(ctx, "main", 1, kick(1)) || s.connected("main", 1) {
		t.Error("a world that is not there was reached")
	}
	got := make(chan uint64, 8)
	serve := func(sub *worldSubscriber) {
		s.register(sub)
		go sub.serve(ctx, func(ev *friendspb.WorldEvent) error { got <- ev.GetKick().Username37; return nil })
	}
	first, second := newWorldSubscriber("main", 1), newWorldSubscriber("main", 1)
	serve(first)
	if !s.send(ctx, "main", 1, kick(1)) || <-got != 1 {
		t.Error("the world was not reached")
	}
	if s.send(ctx, "beta", 1, kick(1)) || s.send(ctx, "main", 2, kick(1)) {
		t.Error("another world was reached")
	}

	// Another stream of the same world takes the place of the first.
	serve(second)
	<-first.gone
	s.deregister(first)
	if !s.send(ctx, "main", 1, kick(2)) || <-got != 2 || !s.connected("main", 1) {
		t.Error("the second stream was not reached")
	}
	s.closeAll()
	<-second.gone
	if s.connected("main", 1) {
		t.Error("still connected after the end")
	}
	s.register(newWorldSubscriber("main", 1)) // closes nothing twice
}

// Whoever sends an event is told whether it went out, and is not told that it
// did not when it still may.
func TestWorldSubscriptions_Sent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newWorldSubscriptions(noopLogger())
		sub := newWorldSubscriber("main", 1)
		s.register(sub)
		var got []uint64
		reads := make(chan bool)
		end := make(chan error, 1)
		go func() {
			end <- sub.serve(t.Context(), func(ev *friendspb.WorldEvent) error {
				if !<-reads {
					return errors.New("the connection broke")
				}
				got = append(got, ev.GetKick().Username37)
				return nil
			})
		}()
		send := func(name uint64, patience time.Duration) <-chan bool {
			sent := make(chan bool, 1)
			go func() {
				ctx, cancel := context.WithTimeout(t.Context(), patience)
				defer cancel()
				sent <- s.send(ctx, "main", 1, kick(name))
			}()
			synctest.Wait()
			return sent
		}
		one := send(1, time.Minute)
		two := send(2, time.Second)
		if <-two {
			t.Error("2 is said to have been sent while the world read nothing")
		}
		three := send(3, time.Minute)
		reads <- true
		if !<-one {
			t.Error("1 is said not to have been sent")
		}
		reads <- true
		if !<-three {
			t.Error("3 is said not to have been sent")
		}
		if len(got) != 2 || got[0] != 1 || got[1] != 3 {
			t.Errorf("the world got %d", got)
		}
		four, five := send(4, time.Minute), send(5, time.Minute)
		reads <- false
		if <-four || <-five || <-end == nil {
			t.Error("something was sent on a broken connection")
		}
	})
}

// A world that reads nothing is cut off, so that it connects again, and is no
// world that a relay reaches until it has.
func TestWorldSubscriptions_Full(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newWorldSubscriptions(noopLogger())
		sub := newWorldSubscriber("main", 1)
		s.register(sub)
		go sub.serve(t.Context(), func(*friendspb.WorldEvent) error { <-sub.done; return errors.New("gone") })
		sent := make(chan bool, maxWaitingEvents+1)
		for range maxWaitingEvents + 1 {
			go func() { sent <- s.send(t.Context(), "main", 1, kick(1)) }()
		}
		synctest.Wait()
		if !s.connected("main", 1) {
			t.Fatal("cut off too early")
		}
		if s.send(t.Context(), "main", 1, kick(1)) || s.connected("main", 1) {
			t.Error("not cut off")
		}
		for range maxWaitingEvents + 1 {
			if <-sent {
				t.Error("said to have been sent")
			}
		}
	})
}
