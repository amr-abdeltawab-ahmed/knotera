package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"knotera/internal/engine"
	"knotera/internal/model"
	"knotera/internal/repository"
)

const maxDefinition = 256 << 10

type Workflows struct {
	repo        *repository.Workflows
	executions  *Executions
	credentials *repository.Credentials
	engine      *engine.Engine
	publicURL   string
}

func NewWorkflows(repo *repository.Workflows, executions *Executions, credentials *repository.Credentials, eng *engine.Engine, publicURL string) *Workflows {
	return &Workflows{repo, executions, credentials, eng, strings.TrimSuffix(publicURL, "/")}
}

func (s *Workflows) List(ctx context.Context, userID string, cursor *string, limit int) ([]model.Workflow, error) {
	workflows, err := s.repo.List(ctx, userID, cursor, limit)
	for i := range workflows {
		workflows[i].WebhookURL = s.webhookURL(workflows[i])
	}
	return workflows, err
}

func (s *Workflows) Get(ctx context.Context, userID, id string) (model.Workflow, error) {
	workflow, err := s.repo.Get(ctx, userID, id)
	workflow.WebhookURL = s.webhookURL(workflow)
	return workflow, err
}

func (s *Workflows) webhookURL(w model.Workflow) string {
	return s.publicURL + "/hooks/" + w.WebhookToken
}

func (s *Workflows) Create(ctx context.Context, userID, name string) (model.Workflow, error) {
	name, err := checkName(name)
	if err != nil {
		return model.Workflow{}, err
	}
	id, err := s.repo.Create(ctx, userID, name, newToken())
	if err != nil {
		return model.Workflow{}, err
	}
	return s.Get(ctx, userID, id)
}

func (s *Workflows) Rename(ctx context.Context, userID, id, name string) (model.Workflow, error) {
	name, err := checkName(name)
	if err != nil {
		return model.Workflow{}, err
	}
	return s.changed(ctx, userID, id, s.repo.Rename(ctx, userID, id, name))
}

func (s *Workflows) Delete(ctx context.Context, userID, id string) error {
	return s.repo.Delete(ctx, userID, id)
}

func (s *Workflows) Save(ctx context.Context, userID, id string, base int, def model.Definition) (model.WorkflowVersion, error) {
	if def.Nodes == nil {
		def.Nodes = []model.Node{}
	}
	if def.Edges == nil {
		def.Edges = []model.Edge{}
	}
	for i := range def.Nodes {
		def.Nodes[i].Name = model.CleanText(def.Nodes[i].Name)
		if def.Nodes[i].Config == nil {
			def.Nodes[i].Config = map[string]any{}
		}
		model.Clean(def.Nodes[i].Config)
	}
	problems := engine.ValidateDraft(def)
	if encoded, err := json.Marshal(def); err != nil {
		return model.WorkflowVersion{}, err
	} else if len(encoded) > maxDefinition {
		problems = append(problems, model.Problem{Message: "The workflow is larger than 256 KiB"})
	}
	if problems != nil {
		return model.WorkflowVersion{}, ValidationError(problems)
	}
	version, err := s.repo.AddVersion(ctx, userID, id, base, def)
	if errors.Is(err, repository.ErrConflict) {
		err = ErrStaleVersion
	}
	return version, err
}

func (s *Workflows) Versions(ctx context.Context, userID, id string, cursor *string, limit int) ([]model.WorkflowVersion, error) {
	if _, err := s.repo.Get(ctx, userID, id); err != nil {
		return nil, err
	}
	return s.repo.Versions(ctx, userID, id, cursor, limit)
}

func (s *Workflows) Version(ctx context.Context, userID, id string, version int) (model.WorkflowVersion, error) {
	return s.repo.Version(ctx, userID, id, version)
}

// Activate makes triggers run the given version.
func (s *Workflows) Activate(ctx context.Context, userID, id string, number int) (model.Workflow, error) {
	version, err := s.runnable(ctx, userID, id, number)
	if err != nil {
		return model.Workflow{}, err
	}
	if trigger := s.engine.Trigger(*version.Definition); trigger.Type == "manual" {
		return model.Workflow{}, ValidationError{{NodeID: trigger.ID, Message: "This workflow starts when you select Run, so it cannot be turned on"}}
	}
	return s.changed(ctx, userID, id, s.repo.Activate(ctx, userID, id, version.ID, s.engine.NextRun(*version.Definition)))
}

// Run starts the latest version once, whatever its trigger is, and returns the
// execution's ID. data takes the place of the webhook's body.
func (s *Workflows) Run(ctx context.Context, userID, id string, data any) (string, error) {
	workflow, err := s.repo.Get(ctx, userID, id)
	if err != nil {
		return "", err
	}
	version, err := s.runnable(ctx, userID, id, workflow.LatestVersion)
	if err != nil {
		return "", err
	}
	if data == nil {
		data = map[string]any{}
	}
	trigger := map[string]any{"body": data}
	switch s.engine.Trigger(*version.Definition).Type {
	case "webhook":
		trigger["headers"], trigger["query"] = map[string]any{}, map[string]any{}
	case "schedule":
		trigger = map[string]any{"scheduled_at": time.Now().UTC().Format(time.RFC3339)}
	}
	return s.executions.start(ctx, id, version.ID, "manual", trigger, nil)
}

// runnable returns a version if it can be executed.
func (s *Workflows) runnable(ctx context.Context, userID, id string, number int) (model.WorkflowVersion, error) {
	version, err := s.repo.Version(ctx, userID, id, number)
	if err != nil {
		return version, err
	}
	problems := s.engine.ValidateRunnable(*version.Definition)
	unusable, err := s.checkCredentials(ctx, userID, *version.Definition)
	if err != nil {
		return version, err
	}
	if problems = append(problems, unusable...); problems != nil {
		return version, ValidationError(problems)
	}
	return version, nil
}

// checkCredentials reports chosen credentials that the user does not have.
func (s *Workflows) checkCredentials(ctx context.Context, userID string, def model.Definition) ([]model.Problem, error) {
	owned, err := s.credentials.List(ctx, userID)
	if err != nil {
		return nil, err
	}
	saved := map[string]model.Credential{}
	for _, c := range owned {
		saved[c.ID] = c
	}
	var problems []model.Problem
	for _, n := range def.Nodes {
		for _, field := range s.engine.Type(n.Type).Fields {
			id, _ := n.Config[field.Name].(string)
			if field.Type != "credential" || id == "" {
				continue
			}
			c := saved[id]
			if !slices.Contains(field.Credentials, c.Type) {
				problems = append(problems, model.Problem{NodeID: n.ID, Field: field.Name, Message: "no longer exists; choose another"})
			} else if s.engine.NeedsConnection(c.Type) && !c.Connected {
				problems = append(problems, model.Problem{NodeID: n.ID, Field: field.Name, Message: "is not connected to an account yet"})
			}
		}
	}
	return problems, nil
}

func (s *Workflows) Deactivate(ctx context.Context, userID, id string) (model.Workflow, error) {
	return s.changed(ctx, userID, id, s.repo.Deactivate(ctx, userID, id))
}

func (s *Workflows) RegenerateToken(ctx context.Context, userID, id string) (model.Workflow, error) {
	return s.changed(ctx, userID, id, s.repo.SetWebhookToken(ctx, userID, id, newToken()))
}

// changed returns the workflow after a successful change.
func (s *Workflows) changed(ctx context.Context, userID, id string, err error) (model.Workflow, error) {
	if err != nil {
		return model.Workflow{}, err
	}
	return s.Get(ctx, userID, id)
}

func checkName(name string) (string, error) {
	name = strings.TrimSpace(model.CleanText(name))
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		return "", ValidationError{{Field: "name", Message: "must have 1 to 100 characters"}}
	}
	return name, nil
}

// newToken returns 256 bits of randomness.
func newToken() string { return rand.Text() + rand.Text() }
