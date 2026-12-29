package openapitest_test

import (
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/openapitest"
)

const document = `
openapi: 3.0.3
paths:
  /things:
    get:
      responses:
        "200":
          $ref: "#/components/responses/Thing"
        "304": {description: Nothing new.}
components:
  responses:
    Thing:
      content:
        application/json:
          schema: {$ref: "#/components/schemas/Thing"}
  schemas:
    Owner:
      type: object
      required: [name, since]
      properties:
        name: {type: string}
        since: {type: string, format: date-time}
    Thing:
      type: object
      required: [id, count, share, kind, big, owner, parts]
      properties:
        id: {type: string, format: uuid}
        count: {type: integer, minimum: 1, maximum: 9, nullable: true}
        share: {type: number, minimum: 0, maximum: 1}
        kind: {type: string, x-extensible-enum: [Round, Square]}
        big: {type: boolean}
        owner: {allOf: [{$ref: "#/components/schemas/Owner"}], nullable: true}
        parts: {type: array, items: {type: string}}
    Loose:
      type: object
      required: [id]
      properties:
        id: {type: string}
        extra: {type: string}
`

// recorder notes that a check complained, and stays green.
type recorder struct {
	testing.TB
	complaint string
}

func (r *recorder) Errorf(format string, _ ...any) { r.complaint = format }

// The checks notice what they are there to notice.
func TestValidate(t *testing.T) {
	doc := openapitest.Load(t, []byte(document))
	schema := doc.Response(t, "/things", 200, "application/json")
	if doc.Response(t, "/things", 304, "application/json") != nil {
		t.Error("an answer without a body has a schema")
	}
	const good = `{"id":"6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41","count":2,"share":0.5,"kind":"Round","big":true,"owner":{"name":"a","since":"2026-12-23T00:00:00Z"},"parts":["x"]}`
	for name, c := range map[string]struct{ old, new, want string }{
		"as it should be":             {"", "", ""},
		"null where it may be":        {`{"name":"a","since":"2026-12-23T00:00:00Z"}`, `null`, ""},
		"no number where it may be":   {`"count":2`, `"count":null`, ""},
		"a field the doc lacks":       {`"big":true`, `"big":true,"new":1`, "does not describe"},
		"a dropped field":             {`"big":true,`, ``, "the schema requires"},
		"a dropped field further in":  {`"name":"a",`, ``, "the schema requires"},
		"a value the doc lacks":       {`"Round"`, `"Flat"`, "is not one of"},
		"a wrong type":                {`"big":true`, `"big":"true"`, "want a boolean"},
		"a string for a number":       {`"count":2`, `"count":"2"`, "want an integer"},
		"no whole number":             {`"count":2`, `"count":2.5`, "is not an integer"},
		"too small":                   {`"count":2`, `"count":0`, "below"},
		"too large":                   {`"count":2`, `"count":10`, "above"},
		"a string for a share":        {`"share":0.5`, `"share":"0.5"`, "want a number"},
		"a share that is too small":   {`"share":0.5`, `"share":-0.1`, "below"},
		"a share that is too large":   {`"share":0.5`, `"share":1.1`, "above"},
		"a whole one":                 {`"share":0.5`, `"share":1`, ""},
		"an id that is no UUID":       {`6f1c0f7e-`, `6f1c0f7e`, "not a UUID"},
		"a time that is not in UTC":   {`00:00:00Z`, `00:00:00+01:00`, "in UTC"},
		"null where none is allowed":  {`"kind":"Round"`, `"kind":null`, "does not allow null"},
		"a wrong thing in a list":     {`["x"]`, `[1]`, "want a string"},
		"no list":                     {`["x"]`, `{}`, "want an array"},
		"something else than a thing": {good, `[]`, "want an object"},
	} {
		r := &recorder{TB: t}
		doc.Validate(r, "x", schema, openapitest.Decode(t, []byte(strings.Replace(good, c.old, c.new, 1))))
		if (r.complaint == "") != (c.want == "") || !strings.Contains(r.complaint, c.want) {
			t.Errorf("%s: %q, want %q", name, r.complaint, c.want)
		}
	}
	// A field that need not be there could be dropped without anyone noticing.
	r := &recorder{TB: t}
	doc.Validate(r, "x", doc.At(t, "components", "schemas", "Loose"), openapitest.Decode(t, []byte(`{"id":"a"}`)))
	if !strings.Contains(r.complaint, "is not required") {
		t.Errorf("an optional property: %q", r.complaint)
	}
}
