-- +goose Up
CREATE TABLE credentials (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       text NOT NULL,
    type       text NOT NULL,
    data       bytea NOT NULL, -- nonce and AES-256-GCM ciphertext
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON credentials (user_id);

-- +goose Down
DROP TABLE credentials;
