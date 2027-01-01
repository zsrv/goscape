package admin

import (
	"context"
	"net"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	ready := false
	srv := NewServer("127.0.0.1:0", func(context.Context) (bool, string, map[string]string) {
		if ready {
			return true, "", nil
		}
		return false, "world: no tick yet", nil
	})
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	if err := Check(t.Context(), srv.Addr()); err == nil || !strings.Contains(err.Error(), "no tick yet") {
		t.Errorf("not ready: %v, want the reason", err)
	}
	ready = true
	if err := Check(t.Context(), srv.Addr()); err != nil {
		t.Errorf("ready: %v", err)
	}
	// The address as it is written for "every address of this machine".
	_, port, _ := net.SplitHostPort(srv.Addr())
	for _, host := range []string{"", "0.0.0.0", "[::]"} {
		if err := Check(t.Context(), host+":"+port); err != nil {
			t.Errorf("admin.listen %q: %v", host, err)
		}
	}
	if err := Check(t.Context(), ""); err == nil {
		t.Error("nobody to ask, and no error")
	}
	if err := srv.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := Check(t.Context(), "127.0.0.1:"+port); err == nil {
		t.Error("the server has stopped, and no error")
	}
}
