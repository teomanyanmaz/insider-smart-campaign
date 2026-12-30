-- +goose Up
ALTER TABLE campaigns
    -- True once the marketer changed the rule that the AI chose.
    ADD COLUMN rule_edited boolean NOT NULL DEFAULT false;
