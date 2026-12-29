-- +goose Up
-- The dashboard asks every second how many messages were just sent.
CREATE INDEX messages_sent ON messages (last_attempt_at) WHERE status = 'sent';
