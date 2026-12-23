-- +goose Up
ALTER TABLE credentials ADD COLUMN token bytea; -- encrypted like data; null until connected

-- +goose Down
ALTER TABLE credentials DROP COLUMN token;
