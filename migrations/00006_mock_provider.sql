-- +goose Up
-- Only for the mock provider. A real one would keep this in its own database.
CREATE SCHEMA mock_provider;

-- What was delivered. A repeated key finds its row and isn't delivered again.
CREATE TABLE mock_provider.deliveries (
    key          uuid PRIMARY KEY, -- The Idempotency-Key header.
    channel      text NOT NULL,
    delivered_at timestamptz NOT NULL DEFAULT now()
);
