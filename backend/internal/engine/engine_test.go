package engine

import (
	"reflect"
	"strings"
	"testing"

	"knotera/internal/model"
	"knotera/internal/node"
)

// graph builds a definition from "type_1:port>type_2" edges and extra node IDs.
func graph(parts ...string) model.Definition {
	var def model.Definition
	seen := map[string]bool{}
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			kind, _, _ := strings.Cut(id, "_")
			config := map[string]any{"condition": "true", "method": "GET", "url": "https://example.com", "items": []any{1.0}}
			def.Nodes = append(def.Nodes, model.Node{ID: id, Type: kind, Config: config})
		}
	}
	for _, part := range parts {
		from, target, isEdge := strings.Cut(part, ">")
		source, port, _ := strings.Cut(from, ":")
		add(source)
		if isEdge {
			add(target)
			def.Edges = append(def.Edges, model.Edge{ID: part, Source: source, SourcePort: port, Target: target})
		}
	}
	return def
}

func TestValidateRunnable(t *testing.T) {
	e := New(nil, nil, node.All(nil, nil), nil, nil, 0)
	for name, test := range map[string]struct {
		def  model.Definition
		want string // part of a problem, or "" for valid
	}{
		"diamond":      {graph("webhook_1:main>if_1", "if_1:true>http_1", "if_1:false>http_2", "http_1:main>http_3", "http_2:main>http_3"), ""},
		"empty":        {graph(), "Add a trigger"},
		"two triggers": {graph("webhook_1:main>http_1", "webhook_2:main>http_1"), "only one trigger"},
		"cycle":        {graph("webhook_1:main>http_1", "http_1:main>http_2", "http_2:main>http_1"), "cycle"},
		"self loop":    {graph("webhook_1:main>http_1", "http_1:main>http_1"), "cycle"},
		"disconnected": {graph("webhook_1:main>http_1", "http_2"), "Not connected"},
		"bad port":     {graph("webhook_1:main>if_1", "if_1:main>http_1"), "no output"},
		"unknown type": {graph("webhook_1:main>nope_1"), "not a known node type"},
		"loop":         {graph("webhook_1:main>loop_1", "loop_1:item>if_1", "if_1:true>http_1", "if_1:false>http_1", "loop_1:done>http_2"), ""},
		"two loops":    {graph("webhook_1:main>loop_1", "loop_1:item>http_1", "loop_1:done>loop_2", "loop_2:item>http_2"), ""},
		"nested loop":  {graph("webhook_1:main>loop_1", "loop_1:item>loop_2", "loop_2:item>http_1"), "another loop"},
		"out of loop":  {graph("webhook_1:main>loop_1", "loop_1:item>http_1", "http_1:main>http_2", "loop_1:done>http_2"), "inside a loop"},
		"into loop":    {graph("webhook_1:main>loop_1", "loop_1:item>http_1", "webhook_1:main>http_1"), "inside a loop"},
	} {
		problems := e.ValidateRunnable(test.def)
		found := test.want == "" && len(problems) == 0
		for _, p := range problems {
			found = found || test.want != "" && strings.Contains(p.Message, test.want)
		}
		if !found {
			t.Errorf("%s: got %v, want %q", name, problems, test.want)
		}
	}

	for name, config := range map[string]map[string]any{
		"missing url":           {"method": "GET"},
		"unknown method":        {"method": "FETCH", "url": "https://example.com"},
		"broken template":       {"method": "GET", "url": "https://example.com/{{ trigger. }}"},
		"unknown name":          {"method": "GET", "url": "https://example.com/{{ env.HOME }}"},
		"broken JSON":           {"method": "POST", "url": "https://example.com", "body": `{"a": {{ trigger.body }}`},
		"nested, in the header": {"method": "GET", "url": "https://example.com", "headers": map[string]any{"a": []any{"{{ ( }}"}}},
	} {
		def := graph("webhook_1:main>http_1")
		def.Nodes[1].Config = config
		if problems := e.ValidateRunnable(def); len(problems) != 1 || problems[0].NodeID != "http_1" {
			t.Errorf("%s: got %v, want one problem in http_1", name, problems)
		}
	}
}

func TestSortNodes(t *testing.T) {
	def := graph("http_3", "http_2:main>http_3", "webhook_1:main>http_1", "http_1:main>http_2", "webhook_1:main>http_3")
	sorted, ok := sortNodes(def)
	var ids []string
	for _, n := range sorted {
		ids = append(ids, n.ID)
	}
	if want := []string{"webhook_1", "http_1", "http_2", "http_3"}; !ok || !reflect.DeepEqual(ids, want) {
		t.Errorf("got %v, want %v", ids, want)
	}
}

func TestResolve(t *testing.T) {
	scope := newScope(
		map[string]any{"body": map[string]any{"id": 12345678.0, "name": `a "quoted" <b>`, "tags": []any{"x"}, "evil": "{{ trigger.body.id }}"}},
		map[string]any{"http_1": map[string]any{"status": 200.0}})
	for source, want := range map[string]any{
		"plain":                             "plain",
		"{{ trigger.body.id }}":             12345678.0,
		"id={{ trigger.body.id }}!":         "id=12345678!",
		"{{ trigger.body.tags }}":           []any{"x"},
		"tags: {{ trigger.body.tags }}":     `tags: ["x"]`,
		"hi {{ trigger.body.name }}":        `hi a "quoted" <b>`,
		"{{ nodes.http_1.status + 1 }}":     201.0,
		"[{{ trigger.body.missing }}]":      "[]",
		"{{ nodes.skipped?.body }}":         nil,
		"{{ trigger.body.evil }}":           "{{ trigger.body.id }}", // data is never evaluated
		"{{ 1 }}{{ 2 }}":                    "12",
		"{{ trigger.body.id > 5 }}":         true,
		"unclosed {{ trigger.body.id ":      "unclosed {{ trigger.body.id ",
		"{{ upper(trigger.body.tags[0]) }}": "X",
	} {
		got, err := resolve(source, scope)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %#v (%v), want %#v", source, got, err, want)
		}
	}
	if _, err := resolve([]any{"{{ nodes.missing.body }}"}, scope); err == nil {
		t.Error("reading a field of a missing node must fail")
	}
}
