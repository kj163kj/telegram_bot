package bot

import "telegram-verify/go-backend/internal/telegram"

func topicMatches(rule map[string]any, topicID int64) bool {
	id := telegram.Int64(rule["topic_id"])
	return id == 0 || id == topicID
}

func topicRules(rules []map[string]any, topicID int64) []map[string]any {
	result := make([]map[string]any, 0, len(rules))
	for _, rule := range rules {
		if topicMatches(rule, topicID) {
			result = append(result, rule)
		}
	}
	return result
}
