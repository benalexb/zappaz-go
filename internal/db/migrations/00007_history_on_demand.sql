-- +goose Up
-- on_demand is true for the messages that somebody asked the phone for. They do not wait for the batches of a login.
ALTER TABLE wa_history_batches ADD COLUMN on_demand boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE wa_history_batches DROP COLUMN on_demand;
