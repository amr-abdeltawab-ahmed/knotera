package repository

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"knotera/internal/model"
)

const workflowFrom = `
	FROM workflows w
	LEFT JOIN workflow_versions a ON a.id = w.active_version_id
	JOIN LATERAL (
		SELECT version, definition FROM workflow_versions
		WHERE workflow_id = w.id ORDER BY version DESC LIMIT 1
	) l ON true `

const workflowColumns = `w.id, w.name, w.webhook_token, w.next_run_at, w.created_at, w.updated_at,
	a.version AS active_version, l.version AS latest_version`

type Workflows struct{ db *pgxpool.Pool }

func NewWorkflows(db *pgxpool.Pool) *Workflows { return &Workflows{db} }

// List returns up to limit workflows, newest first, starting after cursor.
func (r *Workflows) List(ctx context.Context, userID string, cursor *string, limit int) ([]model.Workflow, error) {
	return many[model.Workflow](ctx, r.db, `SELECT `+workflowColumns+workflowFrom+`
		WHERE w.user_id = $1 AND ($2::uuid IS NULL OR w.id < $2)
		ORDER BY w.id DESC LIMIT $3`, userID, cursor, limit)
}

// Get returns the workflow with its latest definition.
func (r *Workflows) Get(ctx context.Context, userID, id string) (model.Workflow, error) {
	return one[model.Workflow](ctx, r.db, `SELECT `+workflowColumns+`, l.definition`+workflowFrom+`
		WHERE w.user_id = $1 AND w.id = $2`, userID, id)
}

// Create inserts a workflow with an empty first version and returns its ID.
func (r *Workflows) Create(ctx context.Context, userID, name, webhookToken string) (string, error) {
	var id string
	err := r.db.QueryRow(ctx, `
		WITH w AS (
			INSERT INTO workflows (user_id, name, webhook_token) VALUES ($1, $2, $3) RETURNING id
		)
		INSERT INTO workflow_versions (workflow_id, version, definition)
		SELECT id, 1, '{"nodes": [], "edges": []}' FROM w
		RETURNING workflow_id`, userID, name, webhookToken).Scan(&id)
	return id, translate(err)
}

func (r *Workflows) Rename(ctx context.Context, userID, id, name string) error {
	return r.changeOne(ctx, `UPDATE workflows SET name = $3, updated_at = now() WHERE user_id = $1 AND id = $2`, userID, id, name)
}

func (r *Workflows) SetWebhookToken(ctx context.Context, userID, id, token string) error {
	return r.changeOne(ctx, `UPDATE workflows SET webhook_token = $3 WHERE user_id = $1 AND id = $2`, userID, id, token)
}

func (r *Workflows) Delete(ctx context.Context, userID, id string) error {
	return r.changeOne(ctx, `DELETE FROM workflows WHERE user_id = $1 AND id = $2`, userID, id)
}

// Activate makes triggers use the given version. nextRun is set for schedules.
func (r *Workflows) Activate(ctx context.Context, userID, id, versionID string, nextRun *time.Time) error {
	return r.changeOne(ctx, `UPDATE workflows SET active_version_id = $3, next_run_at = $4 WHERE user_id = $1 AND id = $2`, userID, id, versionID, nextRun)
}

func (r *Workflows) Deactivate(ctx context.Context, userID, id string) error {
	return r.changeOne(ctx, `UPDATE workflows SET active_version_id = NULL, next_run_at = NULL WHERE user_id = $1 AND id = $2`, userID, id)
}

// AddVersion saves a definition as the next version. It returns ErrConflict if
// base is not the latest version.
func (r *Workflows) AddVersion(ctx context.Context, userID, id string, base int, definition model.Definition) (model.WorkflowVersion, error) {
	var version model.WorkflowVersion
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE workflows SET updated_at = now() WHERE user_id = $1 AND id = $2`, userID, id)
		if err != nil {
			return translate(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		// The update above locks the workflow, so the latest version cannot change here.
		var latest int
		if err := tx.QueryRow(ctx, `SELECT max(version) FROM workflow_versions WHERE workflow_id = $1`, id).Scan(&latest); err != nil {
			return err
		}
		if latest != base {
			return ErrConflict
		}
		version, err = one[model.WorkflowVersion](ctx, tx, `
			INSERT INTO workflow_versions (workflow_id, version, definition) VALUES ($1, $2, $3)
			RETURNING id, version, definition, created_at`, id, base+1, definition)
		return err
	})
	return version, err
}

func (r *Workflows) Versions(ctx context.Context, userID, id string, cursor *string, limit int) ([]model.WorkflowVersion, error) {
	return many[model.WorkflowVersion](ctx, r.db, `
		SELECT v.id, v.version, v.created_at
		FROM workflow_versions v JOIN workflows w ON w.id = v.workflow_id
		WHERE w.user_id = $1 AND w.id = $2 AND ($3::uuid IS NULL OR v.id < $3)
		ORDER BY v.id DESC LIMIT $4`, userID, id, cursor, limit)
}

func (r *Workflows) Version(ctx context.Context, userID, id string, version int) (model.WorkflowVersion, error) {
	return one[model.WorkflowVersion](ctx, r.db, `
		SELECT v.id, v.version, v.definition, v.created_at
		FROM workflow_versions v JOIN workflows w ON w.id = v.workflow_id
		WHERE w.user_id = $1 AND w.id = $2 AND v.version = $3`, userID, id, version)
}

// changeOne runs a statement that must affect a row.
func (r *Workflows) changeOne(ctx context.Context, sql string, args ...any) error {
	tag, err := r.db.Exec(ctx, sql, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return translate(err)
}
