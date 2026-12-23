package engine

import (
	"fmt"
	"regexp"
	"slices"

	"knotera/internal/model"
	"knotera/internal/node"
)

const (
	maxNodes       = 100
	maxAttempts    = 5
	maxTimeoutSecs = 300
)

var nodeID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// ValidateDraft checks that a definition is well-formed enough to be saved.
func ValidateDraft(def model.Definition) []model.Problem {
	var problems []model.Problem
	add := func(id, field, message string) {
		problems = append(problems, model.Problem{NodeID: id, Field: field, Message: message})
	}
	if len(def.Nodes) > maxNodes {
		add("", "nodes", fmt.Sprintf("must have at most %d nodes", maxNodes))
	}
	nodes := map[string]bool{}
	for _, n := range def.Nodes {
		if !nodeID.MatchString(n.ID) {
			add(n.ID, "id", "must start with a letter and use only a-z, 0-9, and _")
		}
		if nodes[n.ID] {
			add(n.ID, "id", "must be unique")
		}
		nodes[n.ID] = true
		if n.MaxAttempts < 0 || n.MaxAttempts > maxAttempts {
			add(n.ID, "max_attempts", fmt.Sprintf("must be at most %d", maxAttempts))
		}
		if n.TimeoutSeconds < 0 || n.TimeoutSeconds > maxTimeoutSecs {
			add(n.ID, "timeout_seconds", fmt.Sprintf("must be at most %d", maxTimeoutSecs))
		}
	}
	edges := map[string]bool{}
	for _, e := range def.Edges {
		if e.ID == "" || edges[e.ID] {
			add("", "edges", "must have unique IDs")
		}
		edges[e.ID] = true
		if !nodes[e.Source] || !nodes[e.Target] {
			add("", "edges", fmt.Sprintf("edge %q must connect existing nodes", e.ID))
		}
	}
	return problems
}

// ValidateRunnable checks that a well-formed definition can be executed.
func (e *Engine) ValidateRunnable(def model.Definition) []model.Problem {
	var problems []model.Problem
	add := func(id, field, message string) {
		problems = append(problems, model.Problem{NodeID: id, Field: field, Message: message})
	}

	var trigger string
	outputs := map[string][]string{}
	for _, n := range def.Nodes {
		t, ok := e.types[n.Type]
		if !ok {
			add(n.ID, "type", "is not a known node type")
			continue
		}
		outputs[n.ID] = t.Outputs
		if t.Kind == "trigger" {
			if trigger != "" {
				add(n.ID, "", "A workflow can have only one trigger")
			}
			trigger = n.ID
		}
		before := len(problems)
		for _, field := range t.Fields {
			if message := checkField(field, n.Config[field.Name]); message != "" {
				add(n.ID, field.Name, message)
			}
		}
		if t.Check != nil && len(problems) == before {
			if field, message := t.Check(n.Config); message != "" {
				add(n.ID, field, message)
			}
		}
	}
	if trigger == "" {
		add("", "", "Add a trigger to start the workflow")
	}
	for _, edge := range def.Edges {
		if ports, ok := outputs[edge.Source]; ok && !slices.Contains(ports, edge.SourcePort) {
			add(edge.Source, "", fmt.Sprintf("has no output %q", edge.SourcePort))
		}
	}
	if _, ok := sortNodes(def); !ok {
		add("", "", "The workflow contains a cycle")
	}
	e.checkLoops(def, add)
	if trigger != "" {
		reachable := reachableFrom(def, trigger)
		for _, n := range def.Nodes {
			if !reachable[n.ID] {
				add(n.ID, "", "Not connected to the trigger")
			}
		}
	}
	return problems
}

func checkField(field node.Field, value any) string {
	if value == nil || value == "" {
		if field.Required {
			return "is required"
		}
		return ""
	}
	if field.Type == "expression" {
		source, ok := value.(string)
		if !ok {
			return "must be an expression"
		}
		if _, err := compile(source); err != nil {
			return "is not a valid expression: " + err.Error()
		}
		return ""
	}
	if field.Type == "credential" { // the service checks that it exists
		if _, ok := value.(string); !ok {
			return "must be a credential"
		}
		return ""
	}
	if field.Type == "select" && !slices.Contains(field.Options, fmt.Sprint(value)) {
		return "is not one of the options"
	}
	// The editor stores text that is not JSON as a string. That is only useful
	// for a single expression that returns the whole value.
	if text, ok := value.(string); ok && field.Type == "json" && template.FindString(text) != text {
		return "must be valid JSON or a single {{ expression }}"
	}
	if err := checkTemplates(value); err != nil {
		return "contains an invalid expression: " + err.Error()
	}
	return ""
}

// sortNodes returns the nodes so that each comes after everything it depends
// on. It returns false if there is a cycle.
func sortNodes(def model.Definition) ([]model.Node, bool) {
	incoming := map[string]int{}
	for _, edge := range def.Edges {
		incoming[edge.Target]++
	}
	var sorted []model.Node
	for _, n := range def.Nodes {
		if incoming[n.ID] == 0 {
			sorted = append(sorted, n)
		}
	}
	byID := map[string]model.Node{}
	for _, n := range def.Nodes {
		byID[n.ID] = n
	}
	for i := 0; i < len(sorted); i++ {
		for _, edge := range def.Edges {
			if edge.Source == sorted[i].ID {
				if incoming[edge.Target]--; incoming[edge.Target] == 0 {
					sorted = append(sorted, byID[edge.Target])
				}
			}
		}
	}
	return sorted, len(sorted) == len(def.Nodes)
}

func reachableFrom(def model.Definition, start string) map[string]bool {
	seen := map[string]bool{start: true}
	queue := []string{start}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, edge := range def.Edges {
			if edge.Source == id && !seen[edge.Target] {
				seen[edge.Target] = true
				queue = append(queue, edge.Target)
			}
		}
	}
	return seen
}
