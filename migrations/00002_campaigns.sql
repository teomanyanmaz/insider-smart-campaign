-- +goose Up
CREATE TABLE campaigns (
    id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    brief               text NOT NULL CHECK (brief <> ''),
    as_of               timestamptz NOT NULL, -- Date windows in the rule count back from here.
    rule                jsonb NOT NULL,
    channels            text[] NOT NULL CHECK (cardinality(channels) > 0 AND channels <@ ARRAY['sms', 'email']),
    channels_from_brief boolean NOT NULL, -- False when the default was used.
    unsupported         jsonb NOT NULL CHECK (jsonb_typeof(unsupported) = 'array'), -- [{"text", "reason", "ignored"}]
    ai_source           text NOT NULL CHECK (ai_source IN ('mock', 'claude')),
    -- Named, because approval and sending will add more.
    status              text NOT NULL DEFAULT 'draft' CONSTRAINT campaigns_status CHECK (status IN ('draft')),
    version             integer NOT NULL DEFAULT 1, -- Goes up with every change.
    created_at          timestamptz NOT NULL DEFAULT now()
);
