-- +goose Up
ALTER TABLE workflows ADD COLUMN next_run_at timestamptz; -- only for active schedules
CREATE INDEX ON workflows (next_run_at) WHERE next_run_at IS NOT NULL;

ALTER TABLE node_executions DROP CONSTRAINT node_executions_status_check;
ALTER TABLE node_executions ADD CONSTRAINT node_executions_status_check
    CHECK (status IN ('running', 'waiting', 'succeeded', 'failed', 'skipped', 'cancelled'));

CREATE INDEX ON executions (finished_at) WHERE finished_at IS NOT NULL; -- for deleting old ones

-- +goose Down
DROP INDEX executions_finished_at_idx;
UPDATE node_executions SET status = 'failed' WHERE status = 'cancelled';
ALTER TABLE node_executions DROP CONSTRAINT node_executions_status_check;
ALTER TABLE node_executions ADD CONSTRAINT node_executions_status_check
    CHECK (status IN ('running', 'waiting', 'succeeded', 'failed', 'skipped'));
ALTER TABLE workflows DROP COLUMN next_run_at;
