-- +goose Up
CREATE TABLE executions (
    id                  uuid PRIMARY KEY DEFAULT uuidv7(),
    workflow_id         uuid NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    workflow_version_id uuid NOT NULL REFERENCES workflow_versions(id) ON DELETE CASCADE,
    trigger_type        text NOT NULL CHECK (trigger_type IN ('webhook', 'manual', 'schedule')),
    trigger_data        jsonb NOT NULL,
    idempotency_key     text,
    status              text NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'running', 'waiting', 'succeeded', 'failed', 'cancelled')),
    error               text,
    claim               int NOT NULL DEFAULT 0,
    recoveries          int NOT NULL DEFAULT 0,
    wake_at             timestamptz DEFAULT now(), -- when a worker may claim it; null when finished
    created_at          timestamptz NOT NULL DEFAULT now(),
    started_at          timestamptz,
    finished_at         timestamptz,
    UNIQUE (workflow_id, idempotency_key)
);
CREATE INDEX ON executions (workflow_id, id DESC);
CREATE INDEX ON executions (workflow_version_id);
CREATE INDEX ON executions (wake_at) WHERE wake_at IS NOT NULL;

CREATE TABLE node_executions (
    execution_id uuid NOT NULL REFERENCES executions(id) ON DELETE CASCADE,
    node_id      text NOT NULL,
    status       text NOT NULL
        CHECK (status IN ('running', 'waiting', 'succeeded', 'failed', 'skipped')),
    attempt      int NOT NULL DEFAULT 1,
    input        jsonb,
    output       jsonb,
    port         text,
    error        text,
    started_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    PRIMARY KEY (execution_id, node_id)
);

-- +goose Down
DROP TABLE node_executions;
DROP TABLE executions;
