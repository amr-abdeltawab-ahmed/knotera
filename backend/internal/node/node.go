// Package node contains the node types a workflow can use. To add one, write
// a function returning a Type and add it to All. The README explains how.
package node

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

// MaxOutput is the largest output a node may produce, in bytes.
const MaxOutput = 1 << 20

type Type struct {
	Type        string   `json:"type"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Icon        string   `json:"icon"`    // an SVG path, drawn as a line in a 24 by 24 box
	Kind        string   `json:"kind"`    // "trigger", "logic", or "action"
	Outputs     []string `json:"outputs"` // ports that edges can start from
	Fields      []Field  `json:"fields"`
	// Pure nodes have no external effects, so re-running them is always safe.
	Pure bool `json:"pure"`
	// Check finds problems between or inside config values that are not
	// expressions. It returns the name of a field and what is wrong with it.
	Check func(config map[string]any) (field, message string) `json:"-"`
	// Run is nil for triggers and loops.
	Run func(ctx context.Context, in Input) (Result, error) `json:"-"`
}

// Field describes one config value. It drives validation and the editor form.
type Field struct {
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Type     string   `json:"type"` // "text", "textarea", "expression", "select", "json", "credential", "timezone", or "secret"
	Help     string   `json:"help,omitempty"`
	Options  []string `json:"options,omitempty"`
	Default  string   `json:"default,omitempty"`
	Required bool     `json:"required"`
	// Credentials lists the accepted types of a "credential" field.
	Credentials []string `json:"credentials,omitempty"`
}

type Input struct {
	Config     map[string]any // expressions are already resolved
	Credential *Credential    // nil if none was chosen
	Previous   map[string]any // outputs of the steps that led here, by ID
	// Key identifies this node run and is the same for every attempt.
	Key string
}

type Result struct {
	Output any
	Port   string // defaults to "main"
	// WaitUntil pauses this path until then. Output and Port are not used.
	WaitUntil time.Time
}

func All(client *http.Client, dialer *net.Dialer) []Type {
	return []Type{
		webhook(), schedule(), manual(),
		ifNode(), switchNode(), filter(), merge(), delay(), loop(),
		httpRequest(client), email(dialer),
		slack(client), discord(client), telegram(client), githubIssue(client), githubComment(client),
		gmail(client), sheetsAppend(client), sheetsRead(client), postgres(dialer),
	}
}

type permanentError struct{ error }

func (e permanentError) Unwrap() error { return e.error }

// Permanent marks an error that a retry cannot fix.
func Permanent(err error) error { return permanentError{err} }

func IsPermanent(err error) bool {
	_, ok := errors.AsType[permanentError](err)
	return ok
}
