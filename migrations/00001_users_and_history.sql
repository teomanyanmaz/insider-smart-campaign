-- +goose Up
CREATE TABLE users (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    first_name    text NOT NULL, -- Empty when unknown.
    last_name     text NOT NULL,
    -- NULL when unknown. An empty string would look like a real address.
    email         text UNIQUE CHECK (email <> ''),
    phone         text UNIQUE CHECK (phone <> ''),
    city          text NOT NULL,
    sms_consent   boolean NOT NULL,
    email_consent boolean NOT NULL,
    created_at    timestamptz NOT NULL
);

CREATE TABLE cart_events (
    id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id  bigint NOT NULL REFERENCES users (id),
    added_at timestamptz NOT NULL
);

CREATE TABLE orders (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id     bigint NOT NULL REFERENCES users (id),
    total_price numeric(12, 2) NOT NULL CHECK (total_price >= 0), -- In TL.
    ordered_at  timestamptz NOT NULL
);

-- Segment rules look up one user's history within a date window.
CREATE INDEX cart_events_user_time ON cart_events (user_id, added_at);
CREATE INDEX orders_user_time ON orders (user_id, ordered_at);
