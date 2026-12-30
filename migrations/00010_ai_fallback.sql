-- +goose Up
ALTER TABLE campaigns
    -- Why the mock AI read the brief instead of Claude. Empty when it didn't take over.
    ADD COLUMN ai_fallback text NOT NULL DEFAULT '' CHECK (ai_fallback IN
        ('', 'key_rejected', 'no_credit', 'busy', 'unreachable', 'too_slow', 'failed')),
    -- The AI that wrote the texts, which can be another one. Empty when no AI did.
    ADD COLUMN texts_source text NOT NULL DEFAULT '' CHECK (texts_source IN ('', 'mock', 'claude')),
    ADD COLUMN texts_fallback text NOT NULL DEFAULT '' CHECK (texts_fallback IN
        ('', 'key_rejected', 'no_credit', 'busy', 'unreachable', 'too_slow', 'failed'));

-- Until now there was only the mock AI. A text that was typed by hand can't be
-- told apart, and calling it the mock's is the careful choice.
UPDATE campaigns SET texts_source = 'mock' WHERE sms_text <> '' OR email_subject <> '' OR email_body <> '';
