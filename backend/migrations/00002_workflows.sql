-- +goose Up
CREATE TABLE workflows (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id           uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name              text NOT NULL,
    webhook_token     text NOT NULL UNIQUE,
    active_version_id uuid,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON workflows (user_id);

CREATE TABLE workflow_versions (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    workflow_id uuid NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    version     int  NOT NULL,
    definition  jsonb NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workflow_id, version),
    UNIQUE (workflow_id, id)
);

-- The active version must belong to the same workflow.
ALTER TABLE workflows
    ADD FOREIGN KEY (id, active_version_id)
    REFERENCES workflow_versions (workflow_id, id);

-- +goose Down
ALTER TABLE workflows DROP COLUMN active_version_id;
DROP TABLE workflow_versions;
DROP TABLE workflows;
