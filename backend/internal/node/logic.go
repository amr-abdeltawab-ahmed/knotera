package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const maxDelay = 365 * 24 * time.Hour

var delayUnits = map[string]time.Duration{
	"seconds": time.Second, "minutes": time.Minute, "hours": time.Hour, "days": 24 * time.Hour,
}

func condition(help string) Field {
	return Field{Name: "condition", Label: "Condition", Type: "expression", Required: true, Help: help}
}

func ifNode() Type {
	return Type{
		Type: "if", Label: "If / Else", Kind: "logic", Outputs: []string{"true", "false"}, Pure: true,
		Icon:        "M3 12h6m0 0c4 0 4-6 8-6h4m-12 6c4 0 4 6 8 6h4M18 3l3 3-3 3m0 6 3 3-3 3",
		Description: "Continues on one of two paths",
		Fields:      []Field{condition("For example: trigger.body.amount > 100")},
		Run: func(_ context.Context, in Input) (Result, error) {
			passed := in.Config["condition"] == true
			return Result{Output: passed, Port: strconv.FormatBool(passed)}, nil
		},
	}
}

func filter() Type {
	return Type{
		Type: "filter", Label: "Filter", Kind: "logic", Outputs: []string{"main"}, Pure: true,
		Icon:        "M3 5h18l-7 8v6l-4-2v-4z",
		Description: "Continues only if a condition is true",
		Fields:      []Field{condition(`For example: trigger.body.status == "paid"`)},
		Run: func(_ context.Context, in Input) (Result, error) {
			if in.Config["condition"] == true {
				return Result{Output: true}, nil
			}
			return Result{Output: false, Port: "stopped"}, nil // no edge can start there
		},
	}
}

const switchCases = 5

// A port with the same name as a field is labelled with the field's value.
func switchNode() Type {
	t := Type{
		Type: "switch", Label: "Switch", Kind: "logic", Pure: true,
		Icon:        "M3 12h6M9 12l6-7h5M9 12h11M9 12l6 7h5",
		Description: "Continues on the path that matches a value",
		Fields:      []Field{{Name: "value", Label: "Value", Type: "text", Required: true, Help: "For example: {{ trigger.body.type }}"}},
	}
	for i := 1; i <= switchCases; i++ {
		name := fmt.Sprintf("case_%d", i)
		t.Fields = append(t.Fields, Field{Name: name, Label: fmt.Sprintf("Case %d", i), Type: "text", Required: i == 1})
		t.Outputs = append(t.Outputs, name)
	}
	t.Outputs = append(t.Outputs, "other")
	t.Run = func(_ context.Context, in Input) (Result, error) {
		value := strings.TrimSpace(Text(in.Config["value"]))
		for _, name := range t.Outputs[:switchCases] {
			if match := strings.TrimSpace(Text(in.Config[name])); match != "" && match == value {
				return Result{Output: value, Port: name}, nil
			}
		}
		return Result{Output: value, Port: "other"}, nil
	}
	return t
}

func merge() Type {
	return Type{
		Type: "merge", Label: "Merge", Kind: "logic", Outputs: []string{"main"}, Fields: []Field{}, Pure: true,
		Icon:        "M3 5h4l6 7h8M3 19h4l6-7M18 9l3 3-3 3",
		Description: "Brings several paths back together",
		Run: func(_ context.Context, in Input) (Result, error) {
			return Result{Output: in.Previous}, nil
		},
	}
}

// The engine runs loops itself, because it must run other nodes for them.
const (
	LoopType = "loop"
	LoopItem = "item" // the port that starts the steps to repeat
	LoopDone = "done"
)

func loop() Type {
	return Type{
		Type: LoopType, Label: "Loop", Kind: "logic", Outputs: []string{LoopItem, LoopDone}, Pure: true,
		Icon:        "M17 2l4 4-4 4M3 11V9a3 3 0 0 1 3-3h15M7 22l-4-4 4-4M21 13v2a3 3 0 0 1-3 3H3",
		Description: "Repeats steps for each item in a list",
		Fields: []Field{
			{Name: "items", Label: "Items", Type: "json", Required: true,
				Help: "A list of up to 1,000 items, such as {{ trigger.body.items }}. The steps after Item run once for each. Done continues when all are finished."},
		},
	}
}

func delay() Type {
	return Type{
		Type: "delay", Label: "Delay", Kind: "logic", Outputs: []string{"main"}, Pure: true,
		Icon:        "M6 3h12M6 21h12M7 3c0 6 10 12 10 18M17 3c0 6-10 12-10 18",
		Description: "Waits before continuing",
		Fields: []Field{
			{Name: "amount", Label: "Wait for", Type: "text", Default: "5", Required: true},
			{Name: "unit", Label: "Unit", Type: "select", Options: []string{"seconds", "minutes", "hours", "days"}, Default: "minutes", Required: true},
		},
		Check: func(config map[string]any) (string, string) {
			if strings.Contains(Text(config["amount"]), "{{") {
				return "", "" // known only when it runs
			}
			if _, err := delayDuration(config); err != nil {
				return "amount", err.Error()
			}
			return "", ""
		},
		Run: func(_ context.Context, in Input) (Result, error) {
			duration, err := delayDuration(in.Config)
			if err != nil {
				return Result{}, Permanent(fmt.Errorf("wait for: %w", err))
			}
			return Result{WaitUntil: time.Now().Add(duration)}, nil
		},
	}
}

func delayDuration(config map[string]any) (time.Duration, error) {
	unit := delayUnits[Text(config["unit"])]
	amount, err := strconv.ParseFloat(strings.TrimSpace(Text(config["amount"])), 64)
	// Written so that NaN is rejected too.
	if err != nil || !(amount >= 0 && amount*float64(unit) <= float64(maxDelay)) {
		return 0, errors.New("must be a number, and at most 365 days")
	}
	return time.Duration(amount * float64(unit)), nil
}

// Text converts a resolved value to text: strings as they are, other values as JSON.
func Text(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	}
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(value) != nil {
		return fmt.Sprint(value)
	}
	return strings.TrimSuffix(out.String(), "\n")
}
