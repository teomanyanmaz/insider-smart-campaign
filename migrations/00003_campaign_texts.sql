-- +goose Up
ALTER TABLE campaigns
    -- Empty when not written yet.
    ADD COLUMN sms_text            text NOT NULL DEFAULT '',
    ADD COLUMN email_subject       text NOT NULL DEFAULT '',
    ADD COLUMN email_body          text NOT NULL DEFAULT '',
    ADD COLUMN first_name_fallback text NOT NULL DEFAULT '', -- For users without a first name.
    -- Who chose the channels. Replaces channels_from_brief, because the marketer can change them now.
    ADD COLUMN channels_source     text NOT NULL DEFAULT 'default' CHECK (channels_source IN ('brief', 'default', 'marketer'));

UPDATE campaigns SET channels_source = 'brief' WHERE channels_from_brief;

ALTER TABLE campaigns
    DROP COLUMN channels_from_brief,
    ALTER COLUMN channels_source DROP DEFAULT;
