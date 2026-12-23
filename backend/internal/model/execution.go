package model

import (
	"encoding/json"
	"strings"
	"time"
)

type Status string

const (
	Queued    Status = "queued"
	Running   Status = "running"
	Waiting   Status = "waiting"
	Succeeded Status = "succeeded"
	Failed    Status = "failed"
	Cancelled Status = "cancelled"
	Skipped   Status = "skipped"
)

type Execution struct {
	ID          string          `json:"id"`
	WorkflowID  string          `json:"workflow_id"`
	Version     int             `json:"version"`
	TriggerType string          `json:"trigger_type"`
	TriggerData json.RawMessage `json:"-"`
	Status      Status          `json:"status"`
	Error       *string         `json:"error"`
	Claim       int             `json:"-"`
	Recoveries  int             `json:"-"`
	CreatedAt   time.Time       `json:"created_at"`
	StartedAt   *time.Time      `json:"started_at"`
	FinishedAt  *time.Time      `json:"finished_at"`
	Definition  *Definition     `json:"definition,omitempty"`
	Nodes       []NodeExecution `json:"nodes,omitempty"`
	// Nodes contains one iteration of the steps inside loops.
	Iteration  int `json:"iteration"`
	Iterations int `json:"iterations"` // started so far; 0 without loops
}

// OutsideLoop is the iteration of nodes that are not inside a loop.
const OutsideLoop = -1

type NodeExecution struct {
	NodeID     string          `json:"node_id"`
	Iteration  int             `json:"-"`
	Status     Status          `json:"status"`
	Attempt    int             `json:"attempt"`
	Input      json.RawMessage `json:"input"`
	Output     json.RawMessage `json:"output"`
	Port       *string         `json:"port"`
	Error      *string         `json:"error"`
	StartedAt  time.Time       `json:"started_at"`
	FinishedAt *time.Time      `json:"finished_at"`
}

// Clean removes NUL characters, which PostgreSQL cannot store, from decoded JSON.
func Clean(value any) any {
	switch v := value.(type) {
	case string:
		return CleanText(v)
	case []any:
		for i := range v {
			v[i] = Clean(v[i])
		}
	case map[string]any:
		for key, item := range v {
			if clean := CleanText(key); clean != key {
				delete(v, key)
				key = clean
			}
			v[key] = Clean(item)
		}
	}
	return value
}

func CleanText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}
