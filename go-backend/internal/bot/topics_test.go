package bot

import "testing"

func TestTopicRuleIsolation(t *testing.T) {
	rules := []map[string]any{{"topic_id": int64(0)}, {"topic_id": int64(12)}, {"topic_id": int64(13)}}
	if got := topicRules(rules, 12); len(got) != 2 || got[1]["topic_id"] != int64(12) {
		t.Fatalf("topic rules=%v", got)
	}
	if got := topicRules(rules, 0); len(got) != 1 {
		t.Fatalf("general rules=%v", got)
	}
}
