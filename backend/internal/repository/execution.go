package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"knotera/internal/model"
)

// ErrLostClaim means another worker owns the execution, or it was cancelled.
var ErrLostClaim = errors.New("execution is no longer owned by this worker")

const executionColumns = `e.id, e.workflow_id, v.version, e.trigger_type, e.status, e.error,
	e.created_at, e.started_at, e.finished_at`

type Executions struct{ db *pgxpool.Pool }

func NewExecutions(db *pgxpool.Pool) *Executions { return &Executions{db} }

// WebhookTarget is what a webhook needs to start an execution.
type WebhookTarget struct {
	WorkflowID string
	VersionID  string
	Definition model.Definition
}

func (r *Executions) WebhookTarget(ctx context.Context, token string) (WebhookTarget, error) {
	return one[WebhookTarget](ctx, r.db, `
		SELECT w.id AS workflow_id, v.id AS version_id, v.definition
		FROM workflows w JOIN workflow_versions v ON v.id = w.active_version_id
		WHERE w.webhook_token = $1`, token)
}

// Create stores a queued execution. If the idempotency key was already used it
// returns the existing execution's ID and false.
func (r *Executions) Create(ctx context.Context, workflowID, versionID, triggerType string, data []byte, key *string) (id string, created bool, err error) {
	err = translate(r.db.QueryRow(ctx, `
		INSERT INTO executions (workflow_id, workflow_version_id, trigger_type, trigger_data, idempotency_key)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (workflow_id, idempotency_key) DO NOTHING
		RETURNING id`, workflowID, versionID, triggerType, data, key).Scan(&id))
	if !errors.Is(err, ErrNotFound) {
		return id, err == nil, err
	}
	err = r.db.QueryRow(ctx, `SELECT id FROM executions WHERE workflow_id = $1 AND idempotency_key = $2`, workflowID, key).Scan(&id)
	return id, false, translate(err)
}

// Claim makes the caller the owner of a due execution, or returns ErrNotFound.
func (r *Executions) Claim(ctx context.Context, id string) (model.Execution, error) {
	return one[model.Execution](ctx, r.db, `
		UPDATE executions e
		SET status = 'running',
		    claim = claim + 1,
		    recoveries = recoveries + (status = 'running')::int,
		    wake_at = now() + interval '60 seconds',
		    started_at = coalesce(started_at, now())
		FROM workflow_versions v
		WHERE e.id = $1 AND v.id = e.workflow_version_id
		  AND e.status IN ('queued', 'waiting', 'running') AND e.wake_at <= now()
		RETURNING `+executionColumns+`, e.claim, e.recoveries, e.trigger_data, v.definition`, id)
}

// Heartbeat extends the claim.
func (r *Executions) Heartbeat(ctx context.Context, id string, claim int) error {
	return r.owned(ctx, `
		UPDATE executions SET wake_at = now() + interval '60 seconds'
		WHERE id = $1 AND claim = $2 AND status = 'running'`, id, claim)
}

// Finish also ends nodes that were still running or waiting.
func (r *Executions) Finish(ctx context.Context, id string, claim int, status model.Status, message *string) error {
	return r.owned(ctx, `
		WITH finished AS (
			UPDATE executions SET status = $3, error = $4, wake_at = NULL, finished_at = now()
			WHERE id = $1 AND claim = $2 AND status = 'running' RETURNING id
		), nodes AS (
			UPDATE node_executions SET status = $3, error = coalesce(error, $4), finished_at = now()
			WHERE execution_id IN (SELECT id FROM finished) AND status IN ('running', 'waiting')
		)
		SELECT id FROM finished`, id, claim, status, message)
}

// Suspend releases an execution until a later time.
func (r *Executions) Suspend(ctx context.Context, id string, claim int, after time.Duration) error {
	return r.owned(ctx, `
		UPDATE executions SET status = 'waiting', wake_at = now() + $3 * interval '1 millisecond'
		WHERE id = $1 AND claim = $2 AND status = 'running'`, id, claim, after.Milliseconds())
}

// Cancel stops an unfinished execution. Its worker notices when it next
// writes or extends its claim. It returns ErrNotFound if already finished.
func (r *Executions) Cancel(ctx context.Context, userID, id string) error {
	err := r.owned(ctx, `
		WITH cancelled AS (
			UPDATE executions e SET status = 'cancelled', wake_at = NULL, finished_at = now()
			FROM workflows w
			WHERE w.id = e.workflow_id AND w.user_id = $1 AND e.id = $2 AND e.status IN ('queued', 'running', 'waiting')
			RETURNING e.id
		), nodes AS (
			UPDATE node_executions SET status = 'cancelled', finished_at = now()
			WHERE execution_id IN (SELECT id FROM cancelled) AND status IN ('running', 'waiting')
		)
		SELECT id FROM cancelled`, userID, id)
	if errors.Is(err, ErrLostClaim) {
		return ErrNotFound
	}
	return translate(err)
}

// Repeat creates an execution with the same version and trigger data.
func (r *Executions) Repeat(ctx context.Context, userID, id string) (string, error) {
	var created string
	err := r.db.QueryRow(ctx, `
		INSERT INTO executions (workflow_id, workflow_version_id, trigger_type, trigger_data)
		SELECT e.workflow_id, e.workflow_version_id, 'manual', e.trigger_data
		FROM executions e JOIN workflows w ON w.id = e.workflow_id
		WHERE w.user_id = $1 AND e.id = $2
		RETURNING id`, userID, id).Scan(&created)
	return created, translate(err)
}

// FireSchedule starts one due schedule and returns the execution's ID, or
// ErrNotFound if none is due. The lock and the single transaction ensure that
// each time fires once, however many instances run. next calculates the
// following time; if it returns nil the schedule stops.
func (r *Executions) FireSchedule(ctx context.Context, next func(model.Definition) *time.Time) (string, error) {
	var id string
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		due, err := one[struct {
			WebhookTarget
			NextRunAt time.Time
		}](ctx, tx, `
			SELECT w.id AS workflow_id, v.id AS version_id, v.definition, w.next_run_at
			FROM workflows w JOIN workflow_versions v ON v.id = w.active_version_id
			WHERE w.next_run_at <= now()
			ORDER BY w.next_run_at LIMIT 1 FOR UPDATE OF w SKIP LOCKED`)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE workflows SET next_run_at = $2 WHERE id = $1`, due.WorkflowID, next(due.Definition)); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			INSERT INTO executions (workflow_id, workflow_version_id, trigger_type, trigger_data)
			VALUES ($1, $2, 'schedule', jsonb_build_object('scheduled_at', $3::text)) RETURNING id`,
			due.WorkflowID, due.VersionID, due.NextRunAt.UTC().Format(time.RFC3339)).Scan(&id)
	})
	return id, err
}

// DeleteOld removes a batch of executions that finished before the given
// number of days ago and returns how many it removed.
func (r *Executions) DeleteOld(ctx context.Context, days int) (int64, error) {
	tag, err := r.db.Exec(ctx, `
		DELETE FROM executions WHERE id IN (
			SELECT id FROM executions WHERE finished_at < now() - $1 * interval '1 day' LIMIT 1000
		)`, days)
	return tag.RowsAffected(), err
}

// SaveNode records a node's state, but only while the claim is held.
func (r *Executions) SaveNode(ctx context.Context, id string, claim int, n model.NodeExecution) error {
	return r.owned(ctx, `
		WITH owned AS (
			SELECT id FROM executions WHERE id = $1 AND claim = $2 AND status = 'running' FOR UPDATE
		)
		INSERT INTO node_executions (execution_id, node_id, status, attempt, input, output, port, error, iteration, finished_at)
		SELECT id, $3, $4, $5, $6, $7, $8, $9, $10, CASE WHEN $4 NOT IN ('running', 'waiting') THEN now() END FROM owned
		ON CONFLICT (execution_id, node_id, iteration) DO UPDATE
		SET status = excluded.status, attempt = excluded.attempt, input = excluded.input, output = excluded.output,
		    port = excluded.port, error = excluded.error, finished_at = excluded.finished_at`,
		id, claim, n.NodeID, n.Status, n.Attempt, n.Input, n.Output, n.Port, n.Error, n.Iteration)
}

func (r *Executions) owned(ctx context.Context, sql string, args ...any) error {
	tag, err := r.db.Exec(ctx, sql, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrLostClaim
	}
	return err
}

// Nodes returns the nodes that ran in the given iterations.
func (r *Executions) Nodes(ctx context.Context, id string, iterations ...int) ([]model.NodeExecution, error) {
	return many[model.NodeExecution](ctx, r.db, `
		SELECT node_id, iteration, status, attempt, input, output, port, error, started_at, finished_at
		FROM node_executions WHERE execution_id = $1 AND iteration = ANY($2) ORDER BY started_at`, id, iterations)
}

// LastIteration returns the last iteration that was started, among the given
// nodes or, if nodes is nil, all of them. It is OutsideLoop if there is none.
func (r *Executions) LastIteration(ctx context.Context, id string, nodes []string) (int, error) {
	var last int
	err := r.db.QueryRow(ctx, `
		SELECT coalesce(max(iteration), -1) FROM node_executions
		WHERE execution_id = $1 AND ($2::text[] IS NULL OR node_id = ANY($2))`, id, nodes).Scan(&last)
	return last, err
}

// Overdue returns executions that should have been picked up by now.
func (r *Executions) Overdue(ctx context.Context) ([]model.Execution, error) {
	return many[model.Execution](ctx, r.db, `
		SELECT id, claim FROM executions
		WHERE wake_at < now() - interval '30 seconds' ORDER BY wake_at LIMIT 500`)
}

func (r *Executions) List(ctx context.Context, userID, workflowID string, status, cursor *string, limit int) ([]model.Execution, error) {
	return many[model.Execution](ctx, r.db, `
		SELECT `+executionColumns+`
		FROM executions e
		JOIN workflows w ON w.id = e.workflow_id
		JOIN workflow_versions v ON v.id = e.workflow_version_id
		WHERE w.user_id = $1 AND w.id = $2
		  AND ($3::text IS NULL OR e.status = $3) AND ($4::uuid IS NULL OR e.id < $4)
		ORDER BY e.id DESC LIMIT $5`, userID, workflowID, status, cursor, limit)
}

func (r *Executions) Get(ctx context.Context, userID, id string) (model.Execution, error) {
	return one[model.Execution](ctx, r.db, `
		SELECT `+executionColumns+`, v.definition
		FROM executions e
		JOIN workflows w ON w.id = e.workflow_id
		JOIN workflow_versions v ON v.id = e.workflow_version_id
		WHERE w.user_id = $1 AND e.id = $2`, userID, id)
}
