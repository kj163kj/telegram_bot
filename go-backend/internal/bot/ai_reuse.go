package bot

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"math"
	"time"

	"telegram-verify/go-backend/internal/aireuse"
)

// aiReuseTTL bounds how long one verdict decides identical messages.
const aiReuseTTL = 2 * time.Hour

// callAIReusing returns a verdict for text. For long enough messages it first
// looks for a verdict given in the last two hours to the same text in the same
// group, for the same purpose and rules; otherwise it calls the AI and stores
// a valid result for reuse. The context sent to the AI is not part of the key.
// reused reports a stored verdict, which says nothing about whether the AI is
// reachable right now. Cache errors never block a review: they fall back to a
// fresh call.
func (r *Runtime) callAIReusing(ctx context.Context, chatID int64, purpose, text string, ruleKey, input any, valid func(map[string]any) bool) (map[string]any, bool, error) {
	if !aireuse.Eligible(text) {
		result, err := r.callAI(ctx, text, input)
		return result, false, err
	}
	content := aireuse.ContentHash(text)
	sum := sha256.Sum256([]byte(mustJSON([]any{chatID, purpose, ruleKey, content})))
	key := hex.EncodeToString(sum[:])
	var raw []byte
	err := r.db.QueryRowContext(ctx, "SELECT result_json FROM ai_verdict_cache WHERE cache_key=? AND expires_at>UTC_TIMESTAMP()", key).Scan(&raw)
	switch {
	case err == nil:
		var result map[string]any
		if json.Unmarshal(raw, &result) == nil && valid(result) {
			if _, err := r.db.ExecContext(ctx, "UPDATE ai_verdict_cache SET hits=hits+1 WHERE cache_key=?", key); err != nil {
				slog.Warn("count reused AI verdict", "chat_id", chatID, "error", err)
			}
			result["verdict_reused"] = true
			return result, true, nil
		}
	case err != sql.ErrNoRows:
		slog.Warn("read reused AI verdict", "chat_id", chatID, "error", err)
	}
	result, err := r.callAI(ctx, text, input)
	if err != nil {
		return nil, false, err
	}
	if valid(result) {
		seconds := int64(aiReuseTTL.Seconds())
		if _, err := r.db.ExecContext(ctx, "INSERT INTO ai_verdict_cache (cache_key,chat_id,content_hash,result_json,expires_at) VALUES (?,?,?,?,UTC_TIMESTAMP()+INTERVAL ? SECOND) ON DUPLICATE KEY UPDATE result_json=?,expires_at=UTC_TIMESTAMP()+INTERVAL ? SECOND,hits=0", key, chatID, content, mustJSON(result), seconds, mustJSON(result), seconds); err != nil {
			slog.Warn("store AI verdict for reuse", "chat_id", chatID, "error", err)
		}
	}
	return result, false, nil
}

func validConfidence(result map[string]any) bool {
	confidence, ok := result["confidence"].(float64)
	return ok && !math.IsNaN(confidence) && confidence >= 0 && confidence <= 1
}

// validReviewVerdict accepts the results the review pipeline acts on without
// treating them as an invalid model reply.
func validReviewVerdict(result map[string]any) bool {
	switch stringValue(result["status"]) {
	case "clean":
		return true
	case "violation", "uncertain":
		return validConfidence(result)
	}
	return false
}

func validMatchVerdict(result map[string]any) bool {
	matched, ok := result["match"].(bool)
	return ok && (!matched || validConfidence(result))
}
