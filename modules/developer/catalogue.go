package developer

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"slices"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	yaml "go.yaml.in/yaml/v2"

	"github.com/zsrv/goscape/modules/hiscore"
	"github.com/zsrv/goscape/pkg/apiaccess"
)

// api is one of goscape's APIs as the portal offers it. What it can do is
// told by its own OpenAPI document, which is part of the program: there is
// nothing here to edit, and nothing that can say something else than the API.
type api struct {
	ID         string // in addresses
	Name       string
	Summary    string
	Permission string
	URL        string // of production, without the version
	TestURL    string
	Try        string // a path that has something to show in the test environment
	Automatic  bool
	PerMinute  int
	Doc        document
	Raw        []byte // the document, with this deployment's addresses
}

// TestPerMinute is every app's limit in the test environment.
func (api) TestPerMinute() int { return apiaccess.TestPerMinute }

// catalogue lists the APIs that the config offers. tokenURL is where the
// account portal gives out tokens.
func catalogue(cfg APIsConfig, tokenURL string) ([]api, error) {
	var out []api
	if c := cfg.Hiscores; c.URL != "" {
		a := api{
			ID: "hiscores", Name: "Hiscores", Permission: apiaccess.HiscoresRead,
			Summary: "How players rank: one player's standing on every board, and the boards themselves.",
			URL:     c.URL, TestURL: c.URL + "/test", Try: "/v1/players/Tester%20001",
			Automatic: c.Approval == approvalAutomatic, PerMinute: c.PerMinute,
		}
		var err error
		if a.Raw, err = withAddresses(hiscore.OpenAPI(), a.URL, a.TestURL, tokenURL); err != nil {
			return nil, fmt.Errorf("the hiscores API's document: %w", err)
		}
		if a.Doc, err = readDocument(a.Raw); err != nil {
			return nil, fmt.Errorf("the hiscores API's document: %w", err)
		}
		out = append(out, a)
	}
	return out, nil
}

// withAddresses puts a deployment's addresses into an API's document in place
// of the ones it is written with.
func withAddresses(doc []byte, production, test, token string) ([]byte, error) {
	for _, r := range []struct{ old, new string }{
		{"  - url: http://localhost:8082\n    description: The module's default listener. Replace it with the address the deployment is published at.\n",
			"  - url: " + strconv.Quote(production) + "\n    description: Production.\n"},
		{"  - url: http://localhost:8082/test\n", "  - url: " + strconv.Quote(test) + "\n"},
		{"tokenUrl: http://localhost:8081/oidc/token\n", "tokenUrl: " + strconv.Quote(token) + "\n"},
	} {
		if bytes.Count(doc, []byte(r.old)) != 1 {
			return nil, fmt.Errorf("%q is not in it, or more than once", r.old)
		}
		doc = bytes.Replace(doc, []byte(r.old), []byte(r.new), 1)
	}
	return doc, nil
}

// document is what a page shows of an OpenAPI document.
type document struct {
	Version    string
	About      template.HTML
	Operations []operation
	Codes      []string // of the errors
}

type operation struct {
	ID          string
	Method      string
	Path        string
	Summary     string
	Description template.HTML
	Parameters  []parameter
	Responses   []response
	Example     string // the body of a good reply, "" when there is none to show
}

type parameter struct {
	Name, In    string
	Required    bool
	Description template.HTML
}

type response struct {
	Status      string
	Description template.HTML
}

// readDocument reads the part of an OpenAPI document that people are shown.
// The descriptions in it are Markdown.
func readDocument(raw []byte) (d document, err error) {
	type described struct {
		Ref         string `yaml:"$ref"`
		Name        string `yaml:"name"`
		In          string `yaml:"in"`
		Required    bool   `yaml:"required"`
		Description string `yaml:"description"`
		Content     map[string]struct {
			Example yaml.MapSlice `yaml:"example"`
		} `yaml:"content"`
	}
	var doc struct {
		Info struct {
			Version     string `yaml:"version"`
			Description string `yaml:"description"`
		} `yaml:"info"`
		Paths map[string]map[string]struct {
			OperationID string               `yaml:"operationId"`
			Tags        []string             `yaml:"tags"`
			Summary     string               `yaml:"summary"`
			Description string               `yaml:"description"`
			Parameters  []described          `yaml:"parameters"`
			Responses   map[string]described `yaml:"responses"`
		} `yaml:"paths"`
		Components struct {
			Parameters map[string]described `yaml:"parameters"`
			Responses  map[string]described `yaml:"responses"`
			Schemas    struct {
				Problem struct {
					Properties struct {
						Code struct {
							Values []string `yaml:"x-extensible-enum"`
						} `yaml:"code"`
					} `yaml:"properties"`
				} `yaml:"Problem"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	// Examples of a scalar (the document about itself) do not fit a
	// mapping; everything else is read all the same.
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		if _, ok := errors.AsType[*yaml.TypeError](err); !ok {
			return d, err
		}
	}
	md := func(s string) template.HTML {
		var buf bytes.Buffer
		if e := goldmark.Convert([]byte(s), &buf); e != nil {
			err = cmp.Or(err, e)
		}
		return template.HTML(buf.String())
	}
	named := func(ref string) string { return ref[strings.LastIndex(ref, "/")+1:] }
	d.Version, d.About = doc.Info.Version, md(doc.Info.Description)
	d.Codes = doc.Components.Schemas.Problem.Properties.Code.Values
	for path, methods := range doc.Paths {
		for method, op := range methods {
			if slices.Contains(op.Tags, "meta") { // the document itself, which the page links to
				continue
			}
			o := operation{ID: op.OperationID, Method: strings.ToUpper(method), Path: path, Summary: op.Summary, Description: md(op.Description)}
			for _, p := range op.Parameters {
				if p.Ref != "" {
					p = doc.Components.Parameters[named(p.Ref)]
				}
				o.Parameters = append(o.Parameters, parameter{p.Name, p.In, p.Required, md(p.Description)})
			}
			for status, r := range op.Responses {
				if r.Ref != "" {
					r = doc.Components.Responses[named(r.Ref)]
				}
				o.Responses = append(o.Responses, response{status, md(r.Description)})
				if ex := r.Content["application/json"].Example; status == "200" && ex != nil {
					var buf bytes.Buffer
					if e := writeJSON(&buf, ex, "\n"); e != nil {
						return d, e
					}
					o.Example = buf.String()
				}
			}
			slices.SortFunc(o.Responses, func(a, b response) int { return cmp.Compare(a.Status, b.Status) })
			d.Operations = append(d.Operations, o)
		}
	}
	slices.SortFunc(d.Operations, func(a, b operation) int { return cmp.Compare(a.Path, b.Path) })
	return d, err
}

// writeJSON writes an example from a document as JSON, with its members in
// the order they are written in. nl is what a line break is at this depth.
func writeJSON(buf *bytes.Buffer, v any, nl string) error {
	list := func(open, end byte, n int, item func(i int) error) error {
		buf.WriteByte(open)
		for i := range n {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.WriteString(nl + "  ")
			if err := item(i); err != nil {
				return err
			}
		}
		buf.WriteString(nl)
		buf.WriteByte(end)
		return nil
	}
	switch v := v.(type) {
	case yaml.MapSlice:
		return list('{', '}', len(v), func(i int) error {
			fmt.Fprintf(buf, "%q: ", fmt.Sprint(v[i].Key))
			return writeJSON(buf, v[i].Value, nl+"  ")
		})
	case []any:
		return list('[', ']', len(v), func(i int) error { return writeJSON(buf, v[i], nl+"  ") })
	}
	b, err := json.Marshal(v)
	buf.Write(b)
	return err
}
