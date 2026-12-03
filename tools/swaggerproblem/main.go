// Command swaggerproblem merges platform-gincommon's shared Swagger 2.0
// Problem Details contract (problem.SwaggerDefinitions, v2.9.0 — PGC-3) into
// the swag-generated document, as the library documents for Swagger 2.0
// services:
//
//   - adds its definitions (ProblemDetails, ValidationError) and its standard
//     responses (#/responses/BadRequest, NotFound, ...);
//   - points every error response of a standard status (problem.StandardResponses)
//     at the shared response, and any other error status (405, 503) at
//     #/definitions/ProblemDetails;
//   - drops the definitions swag generated from gincommon's internal types.
//
// It rewrites docs/swagger/swagger.json, swagger.yaml and the served docs.go
// template the same way. `make swag` runs it after swag init and the tag patch.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"
)

const dir = "docs/swagger"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "swaggerproblem:", err) // a build tool, not a service: stderr is its output
		os.Exit(1)
	}
}

func run() error {
	raw, err := os.ReadFile(filepath.Join(dir, "swagger.json"))
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("parse swagger.json: %w", err)
	}
	if err := merge(doc); err != nil {
		return err
	}

	js, err := marshalJSON(doc)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "swagger.json"), js, 0o644); err != nil {
		return err
	}
	ys, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "swagger.yaml"), ys, 0o644); err != nil {
		return err
	}
	return rewriteDocsGo(doc)
}

// merge applies the shared contract to doc.
func merge(doc map[string]any) error {
	var shared struct {
		Definitions map[string]any `yaml:"definitions"`
		Responses   map[string]any `yaml:"responses"`
	}
	if err := yaml.Unmarshal(problem.SwaggerDefinitions(), &shared); err != nil {
		return fmt.Errorf("parse problem.SwaggerDefinitions: %w", err)
	}
	defs, _ := doc["definitions"].(map[string]any)
	if defs == nil {
		defs = map[string]any{}
	}
	for name := range defs {
		if strings.Contains(name, "platform-gincommon") { // swag's copy of gincommon's internal types
			delete(defs, name)
		}
	}
	for name, d := range shared.Definitions {
		defs[name] = normalise(d)
	}
	doc["definitions"] = defs
	responses := map[string]any{}
	for name, r := range shared.Responses {
		responses[name] = normalise(r)
	}
	doc["responses"] = responses

	standard := problem.StandardResponses()
	paths, _ := doc["paths"].(map[string]any)
	for _, p := range paths {
		ops, _ := p.(map[string]any)
		for _, o := range ops {
			op, _ := o.(map[string]any)
			rs, _ := op["responses"].(map[string]any)
			for code, r := range rs {
				status, err := strconv.Atoi(code)
				if err != nil || status < 400 {
					continue
				}
				if name, ok := standard[status]; ok {
					rs[code] = map[string]any{"$ref": "#/responses/" + name}
					continue
				}
				resp, _ := r.(map[string]any)
				desc, _ := resp["description"].(string)
				if desc == "" {
					desc = strconv.Itoa(status)
				}
				rs[code] = map[string]any{"description": desc, "schema": map[string]any{"$ref": "#/definitions/ProblemDetails"}}
			}
		}
	}
	return nil
}

// normalise turns yaml.v3's map[string]interface{} trees into JSON-safe values.
func normalise(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = normalise(x)
		}
		return out
	case []any:
		for i := range t {
			t[i] = normalise(t[i])
		}
		return t
	default:
		return v
	}
}

func marshalJSON(doc map[string]any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// rewriteDocsGo regenerates docs.go's docTemplate from doc, restoring the
// fields swag fills from SwaggerInfo at runtime.
func rewriteDocsGo(doc map[string]any) error {
	path := filepath.Join(dir, "docs.go")
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	const open = "const docTemplate = `"
	start := bytes.Index(src, []byte(open))
	end := bytes.Index(src, []byte("}`\n\n// SwaggerInfo"))
	if start < 0 || end < 0 {
		return fmt.Errorf("docs.go: docTemplate not found")
	}

	tmpl := make(map[string]any, len(doc))
	for k, v := range doc {
		tmpl[k] = v
	}
	info, _ := doc["info"].(map[string]any)
	tinfo := make(map[string]any, len(info))
	for k, v := range info {
		tinfo[k] = v
	}
	tinfo["description"], tinfo["title"], tinfo["version"] = "@@DESCRIPTION@@", "@@TITLE@@", "@@VERSION@@"
	tmpl["info"] = tinfo
	tmpl["schemes"], tmpl["host"], tmpl["basePath"] = "@@SCHEMES@@", "@@HOST@@", "@@BASEPATH@@"

	js, err := marshalJSON(tmpl)
	if err != nil {
		return err
	}
	body := strings.TrimSuffix(string(js), "\n")
	for from, to := range map[string]string{
		`"@@SCHEMES@@"`:     `{{ marshal .Schemes }}`,
		`"@@DESCRIPTION@@"`: `"{{escape .Description}}"`,
		`"@@TITLE@@"`:       `"{{.Title}}"`,
		`"@@VERSION@@"`:     `"{{.Version}}"`,
		`"@@HOST@@"`:        `"{{.Host}}"`,
		`"@@BASEPATH@@"`:    `"{{.BasePath}}"`,
	} {
		body = strings.ReplaceAll(body, from, to)
	}
	body = strings.ReplaceAll(body, "`", "` + \"`\" + `") // a Go raw string cannot hold a backtick
	body = strings.TrimSuffix(body, "}")

	out := append([]byte{}, src[:start+len(open)]...)
	out = append(out, body...)
	out = append(out, src[end:]...)
	return os.WriteFile(path, out, 0o644)
}
