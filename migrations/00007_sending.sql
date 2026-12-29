-- +goose Up
ALTER TABLE messages
    DROP CONSTRAINT messages_status,
    ADD CONSTRAINT messages_status CHECK (status IN ('queued', 'sent', 'failed', 'unknown', 'skipped_consent', 'skipped_address')),
    ADD COLUMN next_attempt_at  timestamptz NOT NULL DEFAULT now(), -- Not sent before this.
    -- A worker that sends the message holds the lease. Every claim gets a new one, so
    -- a worker that lost it can't change the message any more.
    ADD COLUMN lease            uuid,
    ADD COLUMN lease_until      timestamptz,
    ADD COLUMN attempts         integer NOT NULL DEFAULT 0,
    ADD COLUMN first_attempt_at timestamptz,
    ADD COLUMN last_attempt_at  timestamptz,
    -- True from just before a request until the provider clearly refuses it. It stays
    -- true after a crash, so a message that may have arrived never looks unsent.
    ADD COLUMN maybe_delivered  boolean NOT NULL DEFAULT false,
    ADD COLUMN finished_at      timestamptz,
    ADD CONSTRAINT messages_lease CHECK ((lease IS NULL) = (lease_until IS NULL)),
    ADD CONSTRAINT messages_finished CHECK (CASE status
        WHEN 'queued' THEN finished_at IS NULL
        ELSE finished_at IS NOT NULL AND lease IS NULL END);

-- Workers look for the oldest messages of one channel.
CREATE INDEX messages_queue ON messages (channel, id) WHERE status = 'queued';

-- One row per channel that all workers share.
CREATE TABLE channel_limits (
    channel   text PRIMARY KEY CHECK (channel IN ('sms', 'email')),
    next_slot timestamptz NOT NULL DEFAULT now() -- When the next message may be sent.
);
INSERT INTO channel_limits (channel) VALUES ('sms'), ('email');
