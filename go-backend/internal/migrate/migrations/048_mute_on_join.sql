-- How a verification began. request is a Telegram join request, the only
-- flow before this migration. mute is a member who joined directly and was
-- muted until the verification passes. A token keeps its own method, so a
-- group switching modes finishes pending verifications the way they began.
-- (The statement splitter is not comment aware: no semicolons or quotes here.)
ALTER TABLE quiz_tokens ADD COLUMN join_method VARCHAR(16) NOT NULL DEFAULT 'request';

-- Which flow owns a restriction snapshot. A verification restores only a
-- snapshot it still owns, and a later moderation mute takes ownership.
ALTER TABLE member_restriction_snapshots ADD COLUMN source VARCHAR(16) NOT NULL DEFAULT 'moderation';
