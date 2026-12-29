package developer

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"html/template"
	"slices"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/parser"
	yaml "go.yaml.in/yaml/v2"

	"github.com/zsrv/goscape/modules/feed"
	"github.com/zsrv/goscape/modules/hiscore"
	"github.com/zsrv/goscape/modules/playerdata"
	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/portallogin"
)

// api is one of goscape's APIs as the portal offers it. What it can do is
// told by its own OpenAPI document, which is part of the program: there is
// nothing here to edit, and nothing that can say something else than the API.
type api struct {
	ID         string // in addresses
	Name       string
	Label      string            // Name, with the version when there are several of it
	Version    apiaccess.Version // ID, Name and Permission are its
	Summary    string
	Permission string
	Personal   bool   // it has what is a player's own, and takes their consent
	URL        string // of production, without the version
	TestURL    string
	Try        string // a path that has something to show in the test environment
	Listen     string // one that answers with a stream, "" when there is none
	Automatic  bool
	PerMinute  int
	Doc        document
	Raw        []byte // the document, with this deployment's addresses
}

// TestPerMinute is every app's limit in the test environment.
func (api) TestPerMinute() int { return apiaccess.TestPerMinute }

// catalogue lists the APIs that the config offers. portal is where people
// agree and tokens are given out.
func catalogue(cfg APIsConfig, portal portallogin.Links) ([]api, error) {
	var out []api
	for _, e := range []struct {
		api
		config    APIConfig
		doc       []byte
		writtenAs string // the address its document is written with
	}{
		{api{
			Version: apiaccess.HiscoresV1,
			Summary: "How players rank: one player's standing on every board, and the boards themselves.",
			Try:     "/v1/players/Tester%20001",
		}, cfg.Hiscores, hiscore.OpenAPI(), "http://localhost:8082"},
		{api{
			Version: apiaccess.FeedV1,
			Summary: "What happens in the game, as it happens: who has reached a new level. Ask for it now and then, or listen.",
			Try:     "/v1/events?limit=5", Listen: "/v1/events/stream",
		}, cfg.Feed, feed.OpenAPI(), "http://localhost:8086"},
		{api{
			Version: apiaccess.PlayerDataV1,
			Summary: "What a player lets your app see of one of their characters: how much experience it gained, hour by hour.",
			Try:     "/v1/player/experience?interval=Day&limit=5",
		}, cfg.PlayerData, playerdata.OpenAPI(), "http://localhost:8087"},
	} {
		a, c := e.api, e.config
		if c.URL == "" {
			continue
		}
		a.ID, a.Name, a.Permission = a.Version.Slug(), a.Version.Name, a.Version.Permission
		a.URL, a.TestURL, a.Automatic, a.PerMinute, a.Personal = c.URL, c.URL+"/test", c.Approval == approvalAutomatic, c.PerMinute, apiaccess.Personal(a.Permission)
		var err error
		if a.Raw, err = withAddresses(e.doc, e.writtenAs, a, portal); err != nil {
			return nil, fmt.Errorf("the document of the %s API: %w", a.ID, err)
		}
		if a.Doc, err = readDocument(a.Raw); err != nil {
			return nil, fmt.Errorf("the document of the %s API: %w", a.ID, err)
		}
		out = append(out, a)
	}
	label(out)
	return out, nil
}

// label gives every version of the APIs a name that no other one has.
func label(all []api) {
	for i, a := range all {
		all[i].Label = a.Name
		if slices.ContainsFunc(all, func(b api) bool { return b.Version.API == a.Version.API && b.Version != a.Version }) {
			all[i].Label += fmt.Sprintf(" v%d", a.Version.Major)
		}
	}
}

// withAddresses puts a deployment's addresses into an API's document in place
// of the ones it is written with.
func withAddresses(doc []byte, writtenAs string, a api, portal portallogin.Links) ([]byte, error) {
	type replacement struct{ old, new string }
	all := []replacement{
		{"  - url: " + writtenAs + "\n    description: The module's default listener. Replace it with the address the deployment is published at.\n",
			"  - url: " + strconv.Quote(a.URL) + "\n    description: Production.\n"},
		{"  - url: " + writtenAs + "/test\n", "  - url: " + strconv.Quote(a.TestURL) + "\n"},
		{"tokenUrl: http://localhost:8081/oidc/token\n", "tokenUrl: " + strconv.Quote(portal.Token) + "\n"},
	}
	if a.Personal {
		all = append(all,
			replacement{"authorizationUrl: http://localhost:8081/oidc/authorize\n", "authorizationUrl: " + strconv.Quote(portal.Authorize) + "\n"},
			replacement{"refreshUrl: http://localhost:8081/oidc/token\n", "refreshUrl: " + strconv.Quote(portal.Token) + "\n"})
	}
	for _, r := range all {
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
	Webhooks   []operation // requests that we make; they have no path
	Codes      []string    // of the errors
}

type operation struct {
	ID          string
	Method      string
	Path        string
	Summary     string
	Description template.HTML
	Parameters  []parameter
	Responses   []response
	Example     string // the body of a good reply, or of what a webhook gets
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

// example is an example in an OpenAPI document: JSON, whose members keep their
// order, or text.
type example struct {
	json yaml.MapSlice
	text string
}

func (e *example) UnmarshalYAML(unmarshal func(any) error) error {
	if unmarshal(&e.text) == nil {
		return nil
	}
	return unmarshal(&e.json)
}

// markdown gives headings an id, so that a page can lead to one of them.
var markdown = goldmark.New(goldmark.WithParserOptions(parser.WithAutoHeadingID()))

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
			Example example `yaml:"example"`
		} `yaml:"content"`
	}
	type operationDoc struct {
		OperationID string               `yaml:"operationId"`
		Tags        []string             `yaml:"tags"`
		Summary     string               `yaml:"summary"`
		Description string               `yaml:"description"`
		Parameters  []described          `yaml:"parameters"`
		RequestBody described            `yaml:"requestBody"`
		Responses   map[string]described `yaml:"responses"`
	}
	var doc struct {
		Info struct {
			Version     string `yaml:"version"`
			Description string `yaml:"description"`
		} `yaml:"info"`
		Paths map[string]map[string]operationDoc `yaml:"paths"`
		// What OpenAPI 3.1 has as webhooks, in a document of 3.0.
		Webhooks   map[string]map[string]operationDoc `yaml:"x-webhooks"`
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
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return d, err
	}
	md := func(s string) template.HTML {
		var buf bytes.Buffer
		if e := markdown.Convert([]byte(s), &buf); e != nil {
			err = cmp.Or(err, e)
		}
		return template.HTML(buf.String())
	}
	named := func(ref string) string { return ref[strings.LastIndex(ref, "/")+1:] }
	d.Version, d.About = doc.Info.Version, md(doc.Info.Description)
	d.Codes = doc.Components.Schemas.Problem.Properties.Code.Values
	inJSON := func(of described) string {
		ex := of.Content["application/json"].Example.json
		if ex == nil {
			return ""
		}
		var buf bytes.Buffer
		err = cmp.Or(err, writeJSON(&buf, ex, "\n"))
		return buf.String()
	}
	read := func(path, method string, op operationDoc) operation {
		o := operation{ID: op.OperationID, Method: strings.ToUpper(method), Path: path, Summary: op.Summary, Description: md(op.Description)}
		o.Example = inJSON(op.RequestBody)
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
			if status == "200" && o.Example == "" {
				o.Example = cmp.Or(inJSON(r), r.Content["text/event-stream"].Example.text)
			}
		}
		slices.SortFunc(o.Responses, func(a, b response) int { return cmp.Compare(a.Status, b.Status) })
		return o
	}
	for path, methods := range doc.Paths {
		for method, op := range methods {
			if !slices.Contains(op.Tags, "meta") { // the document itself, which the page links to
				d.Operations = append(d.Operations, read(path, method, op))
			}
		}
	}
	for _, methods := range doc.Webhooks {
		for method, op := range methods {
			d.Webhooks = append(d.Webhooks, read("", method, op))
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
