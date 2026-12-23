package engine

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/vm"

	"knotera/internal/model"
	"knotera/internal/node"
)

var template = regexp.MustCompile(`(?s)\{\{(.*?)\}\}`)

// newScope returns the names expressions can use.
func newScope(trigger any, nodes map[string]any) map[string]any {
	return map[string]any{"trigger": trigger, "nodes": nodes}
}

func compile(source string) (*vm.Program, error) {
	program, err := expr.Compile(source, expr.Env(newScope(map[string]any{}, map[string]any{})))
	return program, explain(err)
}

func evaluate(source string, scope map[string]any) (any, error) {
	program, err := compile(source)
	if err != nil {
		return nil, err
	}
	value, err := expr.Run(program, scope)
	return value, explain(err)
}

// explain shortens expr's errors, which end with a multi-line code excerpt.
func explain(err error) error {
	if err == nil {
		return nil
	}
	message, _, _ := strings.Cut(err.Error(), "\n")
	if strings.Contains(message, "nil") {
		message = "a value it uses is missing: " + strings.ReplaceAll(message, "<nil>", "nothing")
	}
	return errors.New(message)
}

// resolveConfig evaluates every expression in a node's config.
func resolveConfig(t node.Type, n model.Node, scope map[string]any) (map[string]any, error) {
	resolved := map[string]any{}
	for _, field := range t.Fields {
		value, ok := n.Config[field.Name]
		if !ok {
			continue
		}
		var err error
		if field.Type == "credential" {
			// An ID is never an expression.
		} else if field.Type == "expression" {
			source, _ := value.(string)
			if value, err = evaluate(source, scope); err == nil {
				if _, ok := value.(bool); !ok {
					err = fmt.Errorf("must be true or false, got %v", value)
				}
			}
		} else {
			value, err = resolve(value, scope)
		}
		if err != nil {
			return resolved, fmt.Errorf("%s: %w", field.Label, err)
		}
		resolved[field.Name] = value
	}
	return resolved, nil
}

// resolve replaces templates in all strings inside a JSON value.
func resolve(value any, scope map[string]any) (any, error) {
	var err error
	switch v := value.(type) {
	case string:
		return resolveString(v, scope)
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			if out[i], err = resolve(item, scope); err != nil {
				return nil, err
			}
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if out[key], err = resolve(item, scope); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return value, nil
}

func resolveString(s string, scope map[string]any) (any, error) {
	// A string that is exactly one expression keeps the type of its result.
	if m := template.FindStringSubmatch(s); m != nil && m[0] == s {
		return evaluate(m[1], scope)
	}
	var firstErr error
	text := template.ReplaceAllStringFunc(s, func(match string) string {
		value, err := evaluate(match[2:len(match)-2], scope)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return node.Text(value)
	})
	return text, firstErr
}

func checkTemplates(value any) error {
	switch v := value.(type) {
	case string:
		for _, m := range template.FindAllStringSubmatch(v, -1) {
			if _, err := compile(m[1]); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range v {
			if err := checkTemplates(item); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, item := range v {
			if err := checkTemplates(item); err != nil {
				return err
			}
		}
	}
	return nil
}
