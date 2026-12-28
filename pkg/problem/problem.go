// Package problem writes the errors of goscape's JSON APIs.
//
// Every one of them has the same shape: the "problem details" of RFC 9457,
// sent as application/problem+json, with two members of our own. code names
// what went wrong and never changes once an API is in use, so it is what a
// program decides on; retryable says whether the same request may succeed
// later. The document of each API lists the codes it uses.
package problem

import (
	"encoding/json"
	"net/http"
)

// ContentType is the media type RFC 9457 gives an error in JSON.
const ContentType = "application/problem+json"

// Details is the body of an error.
type Details struct {
	// Type is a URI for the kind of problem. "about:blank" is the RFC's own
	// way to say that Title and Status tell the kind; ours is told by Code.
	Type string `json:"type"`
	// Title is the status in words.
	Title string `json:"title"`
	// Status repeats the HTTP status, for a reader who only has the body.
	Status int `json:"status"`
	// Detail says what is wrong with this request and what to do about it,
	// for a person to read. It may be reworded at any time.
	Detail string `json:"detail"`
	// Code is the stable name of the problem, in CamelCase.
	Code string `json:"code"`
	// Retryable is whether the same request may succeed later. When it is
	// false, the request has to change first.
	Retryable bool `json:"retryable"`
}

// New is the problem with the given status, code and detail.
func New(status int, code, detail string) Details {
	return Details{
		Type:   "about:blank",
		Title:  http.StatusText(status),
		Status: status,
		Detail: detail,
		Code:   code,
		// The server's own failures pass; so does a limit on requests.
		Retryable: status >= http.StatusInternalServerError || status == http.StatusTooManyRequests,
	}
}

// Write answers a request with the problem. An error is about one request,
// so nothing may keep it: Cache-Control is no-store. Headers of the kind of
// Retry-After are the caller's to set, before this.
func Write(w http.ResponseWriter, d Details) error {
	h := w.Header()
	h.Set("Content-Type", ContentType)
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(d.Status)
	return json.NewEncoder(w).Encode(d)
}
