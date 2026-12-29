-- +goose Up
-- While a channel is paused, no worker sends on it. NULL means never paused.
ALTER TABLE channel_limits ADD COLUMN paused_until timestamptz;

-- One row per finished request. A message only knows its last attempt, which is
-- not enough to show failures and the real number of requests. A request without a
-- row is one whose worker crashed.
CREATE TABLE send_attempts (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- Not a foreign key, because it would lock the message on every request.
    -- Messages are never deleted.
    message_id uuid NOT NULL,
    channel    text NOT NULL,
    started_at timestamptz NOT NULL, -- When the request left.
    result     text NOT NULL CHECK (result IN
        ('accepted', 'refused', 'limited', 'server_error', 'timeout', 'dropped', 'no_connection', 'unexpected'))
);

-- The dashboard asks for the newest ones.
CREATE INDEX send_attempts_time ON send_attempts (started_at);
