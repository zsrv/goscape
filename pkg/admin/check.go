package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
)

// Check asks the server whose admin.listen is listen whether it is ready. The
// error says why it is not. It is what `goscape --health` does, for a
// container's health check: an image that has goscape and nothing else has no
// other program to ask with.
func Check(ctx context.Context, listen string) error {
	if listen == "" {
		return errors.New("admin.listen is not set, and that is where a server says whether it is ready")
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("admin.listen: %w", err)
	}
	// A server that listens on every address is asked on this machine's own.
	if ip, err := netip.ParseAddr(host); host == "" || err == nil && ip.IsUnspecified() {
		host = "localhost"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/readyz", nil)
	if err != nil {
		return err
	}
	// Not by way of a proxy, whatever the environment says.
	resp, err := (&http.Client{Transport: &http.Transport{}}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var body readyzResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return fmt.Errorf("%s does not answer like goscape: %s, %w", req.URL, resp.Status, err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", body.Status, body.Reason)
	}
	return nil
}
