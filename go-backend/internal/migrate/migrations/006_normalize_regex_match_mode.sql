UPDATE keyword_replies
SET match_mode = 'fuzzy'
WHERE match_type = 'regex' AND match_mode <> 'fuzzy';
