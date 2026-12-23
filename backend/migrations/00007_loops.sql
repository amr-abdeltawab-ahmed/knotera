-- +goose Up
ALTER TABLE node_executions ADD COLUMN iteration int NOT NULL DEFAULT -1; -- -1 outside loops
ALTER TABLE node_executions DROP CONSTRAINT node_executions_pkey;
ALTER TABLE node_executions ADD PRIMARY KEY (execution_id, node_id, iteration);

-- +goose Down
DELETE FROM node_executions WHERE iteration > -1;
ALTER TABLE node_executions DROP CONSTRAINT node_executions_pkey;
ALTER TABLE node_executions DROP COLUMN iteration;
ALTER TABLE node_executions ADD PRIMARY KEY (execution_id, node_id);
