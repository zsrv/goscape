// Package openapitest holds an API to its OpenAPI document. A description that
// is only written by hand goes stale without anyone noticing, so each API of
// ours has an openapi_test.go that checks what its handlers really answer
// against the document's schemas (Doc.Validate).
//
// The check is stricter than the document. The document leaves objects open,
// because to whoever uses an API a new field is not a change to break on; here
// every property has to be required and none may be there that the document
// lacks, so that a field added to or dropped from a response is noticed.
//
// It is for tests: nothing else imports it.
package openapitest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	yaml "go.yaml.in/yaml/v2"
)

// TB is the part of *testing.T that is used here, so that a test can watch a
// check fail without failing itself.
type TB interface {
	Helper()
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
}

// Doc is an OpenAPI document as plain maps and slices.
type Doc map[string]any

// Load reads a document.
func Load(t TB, raw []byte) Doc {
	t.Helper()
	var v any
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("openapi.yaml does not parse: %v", err)
	}
	doc, ok := plainYAML(v).(map[string]any)
	if !ok {
		t.Fatalf("openapi.yaml is not a mapping")
	}
	return doc
}

// plainYAML turns yaml.v2's map[any]any into map[string]any all the way down.
func plainYAML(v any) any {
	switch x := v.(type) {
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = plainYAML(val)
		}
		return out
	case []any:
		for i := range x {
			x[i] = plainYAML(x[i])
		}
		return x
	default:
		return v
	}
}

// At walks nested mappings: doc.At(t, "paths", "/v1/skills", "get").
func (s Doc) At(t TB, keys ...string) map[string]any {
	t.Helper()
	cur := map[string]any(s)
	for i, k := range keys {
		next, ok := cur[k].(map[string]any)
		if !ok {
			t.Fatalf("openapi.yaml has no mapping at %s", strings.Join(keys[:i+1], " > "))
		}
		cur = next
	}
	return cur
}

// Deref follows a {"$ref": "#/a/b/c"} to the node it names.
func (s Doc) Deref(t TB, node map[string]any) map[string]any {
	t.Helper()
	for {
		ref, ok := node["$ref"].(string)
		if !ok {
			return node
		}
		node = s.At(t, strings.Split(strings.TrimPrefix(ref, "#/"), "/")...)
	}
}

// Response is the schema the document gives for a path, status and
// content type; nil when that response is documented as having no body.
func (s Doc) Response(t TB, path string, status int, contentType string) map[string]any {
	t.Helper()
	responses := s.At(t, "paths", path, "get", "responses")
	raw, ok := responses[strconv.Itoa(status)].(map[string]any)
	if !ok {
		t.Fatalf("openapi.yaml: GET %s does not document status %d", path, status)
	}
	resp := s.Deref(t, raw)
	content, ok := resp["content"].(map[string]any)
	if !ok {
		return nil
	}
	media, ok := content[contentType].(map[string]any)
	if !ok {
		t.Fatalf("openapi.yaml: GET %s %d does not document content type %s", path, status, contentType)
	}
	return media["schema"].(map[string]any)
}

// Validate checks a decoded JSON value (json.Number for numbers) against a
// schema, for the part of OpenAPI 3.0's schema language
// that our documents use.
func (s Doc) Validate(t TB, where string, schema map[string]any, v any) {
	t.Helper()
	nullable, _ := schema["nullable"].(bool)
	if all, ok := schema["allOf"].([]any); ok {
		if v == nil && nullable {
			return
		}
		for _, part := range all {
			s.Validate(t, where, part.(map[string]any), v)
		}
		return
	}
	schema = s.Deref(t, schema)
	if n, ok := schema["nullable"].(bool); ok && n {
		nullable = true
	}
	if v == nil {
		if !nullable {
			t.Errorf("%s: null, and the schema does not allow null", where)
		}
		return
	}
	switch typ := schema["type"]; typ {
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			t.Errorf("%s: %T, want an object", where, v)
			return
		}
		props, _ := schema["properties"].(map[string]any)
		var required []string
		for _, r := range schema["required"].([]any) {
			required = append(required, r.(string))
		}
		for name := range props {
			if !slices.Contains(required, name) {
				t.Errorf("%s: property %q is not required in the schema; a dropped field would go unnoticed", where, name)
			}
		}
		for _, name := range required {
			if _, ok := obj[name]; !ok {
				t.Errorf("%s: the response has no %q, which the schema requires", where, name)
			}
		}
		for name, val := range obj {
			sub, ok := props[name].(map[string]any)
			if !ok {
				t.Errorf("%s: the response has %q, which the schema does not describe", where, name)
				continue
			}
			s.Validate(t, where+"."+name, sub, val)
		}
	case "array":
		arr, ok := v.([]any)
		if !ok {
			t.Errorf("%s: %T, want an array", where, v)
			return
		}
		for i, item := range arr {
			s.Validate(t, fmt.Sprintf("%s[%d]", where, i), schema["items"].(map[string]any), item)
		}
	case "string":
		str, ok := v.(string)
		if !ok {
			t.Errorf("%s: %T, want a string", where, v)
			return
		}
		if schema["format"] == "uuid" {
			if id, err := uuid.Parse(str); err != nil || id.String() != str {
				t.Errorf("%s: %q is not a UUID as it is written", where, str)
			}
		}
		if schema["format"] == "date-time" {
			if _, err := time.Parse(time.RFC3339, str); err != nil || !strings.HasSuffix(str, "Z") {
				t.Errorf("%s: %q is not an RFC 3339 time in UTC", where, str)
			}
		}
		// An enum that is said to grow is one a new value does not break; we
		// still want each value the code sends to be in it.
		if enum, ok := schema["x-extensible-enum"].([]any); ok && !slices.Contains(enum, any(str)) {
			t.Errorf("%s: %q is not one of %v", where, str, enum)
		}
	case "integer":
		num, ok := v.(json.Number)
		if !ok {
			t.Errorf("%s: %T, want an integer", where, v)
			return
		}
		n, err := num.Int64()
		if err != nil {
			t.Errorf("%s: %s is not an integer", where, num)
			return
		}
		if lo, ok := schema["minimum"].(int); ok && n < int64(lo) {
			t.Errorf("%s: %d is below the schema's minimum %d", where, n, lo)
		}
		if hi, ok := schema["maximum"].(int); ok && n > int64(hi) {
			t.Errorf("%s: %d is above the schema's maximum %d", where, n, hi)
		}
	case "number":
		num, ok := v.(json.Number)
		if !ok {
			t.Errorf("%s: %T, want a number", where, v)
			return
		}
		n, err := num.Float64()
		if err != nil {
			t.Errorf("%s: %s is not a number", where, num)
			return
		}
		if lo, ok := schema["minimum"].(int); ok && n < float64(lo) {
			t.Errorf("%s: %v is below the schema's minimum %d", where, n, lo)
		}
		if hi, ok := schema["maximum"].(int); ok && n > float64(hi) {
			t.Errorf("%s: %v is above the schema's maximum %d", where, n, hi)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			t.Errorf("%s: %T, want a boolean", where, v)
		}
	default:
		t.Errorf("%s: the test's validator does not know schema type %v", where, typ)
	}
}

// Decode decodes a body, keeping integers exact.
func Decode(t TB, body []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("response is not JSON: %v; body %s", err, body)
	}
	return v
}
