package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"knotera/internal/model"
	"knotera/internal/repository"
	"knotera/internal/worker"
)

type Executions struct {
	repo        *repository.Executions
	credentials *repository.Credentials
	queue       *worker.Queue
}

func NewExecutions(repo *repository.Executions, credentials *repository.Credentials, queue *worker.Queue) *Executions {
	return &Executions{repo, credentials, queue}
}

func (s *Executions) List(ctx context.Context, userID, workflowID string, status, cursor *string, limit int) ([]model.Execution, error) {
	return s.repo.List(ctx, userID, workflowID, status, cursor, limit)
}

// If it has a loop, the result contains the given iteration, or the last one if nil.
func (s *Executions) Get(ctx context.Context, userID, id string, iteration *int) (model.Execution, error) {
	exec, err := s.repo.Get(ctx, userID, id)
	if err != nil {
		return exec, err
	}
	last, err := s.repo.LastIteration(ctx, id, nil)
	if err != nil {
		return exec, err
	}
	exec.Iteration, exec.Iterations = max(last, 0), last+1
	if iteration != nil {
		exec.Iteration = min(max(*iteration, 0), exec.Iteration)
	}
	exec.Nodes, err = s.repo.Nodes(ctx, id, model.OutsideLoop, exec.Iteration)
	return exec, err
}

// WebhookTarget finds the active workflow that a webhook token belongs to.
func (s *Executions) WebhookTarget(ctx context.Context, token string) (repository.WebhookTarget, error) {
	target, err := s.repo.WebhookTarget(ctx, token)
	if err == nil && !slices.ContainsFunc(target.Definition.Nodes, func(n model.Node) bool { return n.Type == "webhook" }) {
		err = ErrNotFound
	}
	return target, err
}

// VerifySignature checks the request if the webhook step asks for it. Any
// problem with the credential rejects the request.
func (s *Executions) VerifySignature(ctx context.Context, target repository.WebhookTarget, header http.Header, body []byte) error {
	for _, n := range target.Definition.Nodes {
		id, _ := n.Config["credential"].(string)
		if n.Type != "webhook" || id == "" {
			continue
		}
		credential, err := s.credentials.ForWorkflow(ctx, target.WorkflowID, id)
		if err != nil {
			slog.Error("webhook signature cannot be checked", "workflow_id", target.WorkflowID, "error", err)
			return ErrBadSignature
		}
		mac := hmac.New(sha256.New, []byte(credential.Values["secret"]))
		mac.Write(body)
		sent, err := hex.DecodeString(strings.TrimPrefix(header.Get(credential.Values["header"]), "sha256="))
		if credential.Type != "webhook_signature" || err != nil || !hmac.Equal(sent, mac.Sum(nil)) {
			return ErrBadSignature
		}
	}
	return nil
}

// StartWebhook starts an execution, or returns the existing one if the key was used before.
func (s *Executions) StartWebhook(ctx context.Context, target repository.WebhookTarget, data map[string]any, key *string) (string, error) {
	return s.start(ctx, target.WorkflowID, target.VersionID, "webhook", data, key)
}

// start stores an execution and hands it to the workers.
func (s *Executions) start(ctx context.Context, workflowID, versionID, triggerType string, data map[string]any, key *string) (string, error) {
	encoded, err := json.Marshal(model.Clean(data))
	if err != nil {
		return "", err
	}
	id, created, err := s.repo.Create(ctx, workflowID, versionID, triggerType, encoded, key)
	if err == nil && created {
		s.enqueue(ctx, id)
	}
	return id, err
}

func (s *Executions) enqueue(ctx context.Context, id string) {
	if err := s.queue.Enqueue(ctx, id, 0, 0); err != nil {
		slog.Warn("enqueue failed; the sweeper will retry", "execution_id", id, "error", err)
	}
}

// Cancel stops an unfinished execution.
func (s *Executions) Cancel(ctx context.Context, userID, id string) (model.Execution, error) {
	cancelErr := s.repo.Cancel(ctx, userID, id)
	exec, err := s.Get(ctx, userID, id, nil)
	if err == nil && errors.Is(cancelErr, ErrNotFound) {
		return exec, ErrFinished
	}
	return exec, errors.Join(cancelErr, err)
}

// Repeat runs an execution again with the same version and trigger data.
func (s *Executions) Repeat(ctx context.Context, userID, id string) (string, error) {
	created, err := s.repo.Repeat(ctx, userID, id)
	if err == nil {
		s.enqueue(ctx, created)
	}
	return created, err
}
