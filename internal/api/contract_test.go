package api_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"

	"repomind/internal/api"
	"repomind/internal/service"
	"repomind/internal/testkit"
)

type object = map[string]any

var contract = sync.OnceValue(func() object {
	raw, err := os.ReadFile("../../openapi.yaml")
	if err != nil {
		panic(err)
	}
	var doc object
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		panic(err)
	}
	return doc
})

func resolve(node object) object {
	for {
		ref, ok := node["$ref"].(string)
		if !ok {
			return node
		}
		node = contract()
		for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			node = node[part].(object)
		}
	}
}

// check reports where value differs from schema. Fields that the contract does
// not mention count as differences, so the generated client cannot miss any.
func check(at string, schema object, value any) []string {
	schema = resolve(schema)
	if value == nil {
		if schema["nullable"] == true {
			return nil
		}
		return []string{at + " is null"}
	}
	if all, ok := schema["allOf"].([]any); ok {
		return check(at, all[0].(object), value)
	}
	if enum, ok := schema["enum"].([]any); ok && !slices.Contains(enum, value) {
		return []string{fmt.Sprintf("%s has undocumented value %v", at, value)}
	}
	wrong := []string{fmt.Sprintf("%s is %T, not %v", at, value, schema["type"])}
	switch schema["type"] {
	case "object":
		got, ok := value.(object)
		if !ok {
			return wrong
		}
		var problems []string
		properties := schema["properties"].(object)
		required, _ := schema["required"].([]any)
		for _, name := range required {
			if _, ok := got[name.(string)]; !ok {
				problems = append(problems, fmt.Sprintf("%s.%s is missing", at, name))
			}
		}
		for name, v := range got {
			p, ok := properties[name].(object)
			if !ok {
				problems = append(problems, fmt.Sprintf("%s.%s is not documented", at, name))
				continue
			}
			problems = append(problems, check(at+"."+name, p, v)...)
		}
		return problems
	case "array":
		items, ok := value.([]any)
		if !ok {
			return wrong
		}
		var problems []string
		for i, v := range items {
			problems = append(problems, check(fmt.Sprintf("%s[%d]", at, i), schema["items"].(object), v)...)
		}
		return problems
	case "string":
		if _, ok := value.(string); !ok {
			return wrong
		}
	case "integer", "number":
		if _, ok := value.(float64); !ok {
			return wrong
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return wrong
		}
	default:
		return []string{fmt.Sprintf("%s has no supported schema type", at)}
	}
	return nil
}

// documentedPath finds the contract path for a request path. A path without
// parameters wins over one with them, as it does in the router.
func documentedPath(path string) (object, bool) {
	paths := contract()["paths"].(object)
	if item, ok := paths[path]; ok {
		return item.(object), true
	}
	parts := strings.Split(path, "/")
	for template, item := range paths {
		want := strings.Split(template, "/")
		matches := len(want) == len(parts)
		for i := 0; matches && i < len(want); i++ {
			matches = strings.HasPrefix(want[i], "{") || want[i] == parts[i]
		}
		if matches {
			return item.(object), true
		}
	}
	return nil, false
}

func checkResponse(t *testing.T, method, path string, status int, body []byte) {
	t.Helper()
	item, ok := documentedPath(path)
	if !ok {
		return // Requests to unknown routes are part of the tests.
	}
	operation := item[strings.ToLower(method)].(object)
	response, ok := operation["responses"].(object)[fmt.Sprint(status)].(object)
	if !ok {
		t.Errorf("%s %s: status %d is not documented", method, path, status)
		return
	}
	content, ok := resolve(response)["content"].(object)
	if !ok {
		if len(body) != 0 {
			t.Errorf("%s %s: undocumented body %s", method, path, body)
		}
		return
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Errorf("%s %s: %v", method, path, err)
		return
	}
	for _, problem := range check("body", content["application/json"].(object)["schema"].(object), value) {
		t.Errorf("%s %s (%d) does not match openapi.yaml: %s", method, path, status, problem)
	}
}

func TestRoutesMatchTheContract(t *testing.T) {
	srv := api.New(service.New(nil, testkit.Registry(), nil), "", "test", slog.New(slog.DiscardHandler), api.SignIn{})
	var served, documented []string
	for _, r := range srv.Router().Routes() {
		parts := strings.Split(r.Path, "/")
		for i, p := range parts {
			if name, ok := strings.CutPrefix(p, ":"); ok {
				parts[i] = "{" + name + "}"
			}
		}
		served = append(served, r.Method+" "+strings.Join(parts, "/"))
	}
	for path, item := range contract()["paths"].(object) {
		for method := range item.(object) {
			if method != "parameters" {
				documented = append(documented, strings.ToUpper(method)+" "+path)
			}
		}
	}
	sort.Strings(served)
	sort.Strings(documented)
	if !slices.Equal(served, documented) {
		t.Fatalf("served:\n%s\n\ndocumented:\n%s", strings.Join(served, "\n"), strings.Join(documented, "\n"))
	}
}
