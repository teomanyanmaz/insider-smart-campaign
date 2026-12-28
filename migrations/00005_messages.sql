-- +goose Up
-- One row per recipient and channel. This is also the queue.
CREATE TABLE messages (
    -- Also the idempotency key for the provider. Version 7 grows over time, so the
    -- messages of a campaign can be read page by page in the order they were made.
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    campaign_id bigint NOT NULL REFERENCES campaigns (id),
    user_id     bigint NOT NULL REFERENCES users (id),
    channel     text NOT NULL,
    -- Everything the provider gets is saved here, so nothing can change after the approval.
    address     text NOT NULL CHECK (address <> ''),
    subject     text, -- Only for an email.
    body        text NOT NULL CHECK (body <> ''),
    -- Named, because sending will add more.
    status      text NOT NULL DEFAULT 'queued' CONSTRAINT messages_status CHECK (status IN ('queued')),
    -- Nobody gets the same message twice.
    CONSTRAINT messages_once UNIQUE (campaign_id, user_id, channel),
    -- The backend checks this first. This is the last safety net.
    CONSTRAINT messages_limits CHECK (CASE channel
        WHEN 'sms' THEN subject IS NULL AND char_length(body) <= 160
        WHEN 'email' THEN subject IS NOT NULL AND subject <> '' AND char_length(subject) <= 80
        ELSE false END)
);

CREATE INDEX messages_campaign ON messages (campaign_id, id);
