-- How the AI review keyword gate matches, as keyword replies do: keyword or
-- regex, and for keywords fuzzy (contains) or exact (the whole message).
-- Existing gates keep fuzzy keywords, their behaviour so far.
-- (The statement splitter is not comment aware: no semicolons or quotes here.)
ALTER TABLE spam_filter_settings ADD COLUMN keyword_gate_match_type VARCHAR(16) NOT NULL DEFAULT 'keyword';
ALTER TABLE spam_filter_settings ADD COLUMN keyword_gate_match_mode VARCHAR(16) NOT NULL DEFAULT 'fuzzy';
