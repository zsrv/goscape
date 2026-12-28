package problem

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWrite(t *testing.T) {
	rec := httptest.NewRecorder()
	if err := Write(rec, New(http.StatusNotFound, "PlayerNotFound", "nobody")); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/problem+json" ||
		rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("%d, %v", rec.Code, rec.Header())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]any{
		"type": "about:blank", "title": "Not Found", "status": float64(404),
		"detail": "nobody", "code": "PlayerNotFound", "retryable": false,
	} {
		if got[k] != want {
			t.Errorf("%s = %v, want %v", k, got[k], want)
		}
	}
	if len(got) != 6 {
		t.Errorf("members: %v", got)
	}
}

// Waiting helps against a limit and against the server's own failures, and
// against nothing the caller did.
func TestRetryable(t *testing.T) {
	for status, want := range map[int]bool{400: false, 401: false, 403: false, 404: false, 409: false, 429: true, 500: true, 503: true} {
		if got := New(status, "X", "").Retryable; got != want {
			t.Errorf("%d: retryable = %v, want %v", status, got, want)
		}
	}
}
