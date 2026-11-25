package ondemand

import (
	"embed"
	"fmt"
	"html/template"
)

// templatesFS embeds the rs2.cgi HTML bootstrap templates. They are
// Engine-TS's view/client.ejs and view/java.ejs @2e3bcf43 with the EJS
// substitutions rewritten for Go html/template (<%= var %> -> {{.Var}}) and
// nothing else changed, with one addition: client.html keeps the
// `{{if .Token}}` cookie line of goscape's ws_token_protection option, which
// TS does not have at this pin. With that option off (the default) the page is TS's.
// See rs2cgi.go for the request dispatch.
//
//go:embed templates/client.html templates/java.html
var templatesFS embed.FS

// rs2cgiTemplates is the parsed template set, indexed by base name
// ("client.html", "java.html"). Parsed once at package init so a malformed
// embedded template surfaces as a fatal startup error rather than a runtime
// 500 on the first /rs2.cgi request.
var rs2cgiTemplates = func() *template.Template {
	t, err := template.ParseFS(templatesFS, "templates/*.html")
	if err != nil {
		panic(fmt.Errorf("ondemand: parse rs2.cgi templates: %w", err))
	}
	return t
}()
