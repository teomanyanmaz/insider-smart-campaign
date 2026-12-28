-- +goose Up
ALTER TABLE campaigns
    DROP CONSTRAINT campaigns_status,
    ADD CONSTRAINT campaigns_status CHECK (status IN ('draft', 'approved')),
    ADD COLUMN approved_at            timestamptz,
    -- Saved, because counting again later would give other numbers.
    ADD COLUMN approved_total_users   integer,
    ADD COLUMN approved_matched_users integer,
    ADD CONSTRAINT campaigns_approval CHECK (
        num_nonnulls(approved_at, approved_total_users, approved_matched_users) = CASE status WHEN 'approved' THEN 3 ELSE 0 END);
