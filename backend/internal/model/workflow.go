package model

import "time"

type Workflow struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	ActiveVersion *int        `json:"active_version"` // nil when disabled
	LatestVersion int         `json:"latest_version"`
	NextRunAt     *time.Time  `json:"next_run_at"` // only for active schedules
	WebhookToken  string      `json:"-"`
	WebhookURL    string      `json:"webhook_url"`
	Definition    *Definition `json:"definition,omitempty"`
	CreatedAt     time.Time   `json:"created_at"`
	UpdatedAt     time.Time   `json:"updated_at"`
}

type WorkflowVersion struct {
	ID         string      `json:"id"`
	Version    int         `json:"version"`
	Definition *Definition `json:"definition,omitempty"`
	CreatedAt  time.Time   `json:"created_at"`
}

type Definition struct {
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}

type Node struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Position struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	} `json:"position"`
	Config         map[string]any `json:"config"`
	TimeoutSeconds int            `json:"timeout_seconds,omitempty"`
	MaxAttempts    int            `json:"max_attempts,omitempty"`
}

type Edge struct {
	ID         string `json:"id"`
	Source     string `json:"source"`
	SourcePort string `json:"source_port"`
	Target     string `json:"target"`
}

// Problem is one thing wrong with user input.
type Problem struct {
	NodeID  string `json:"node_id,omitempty"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}
