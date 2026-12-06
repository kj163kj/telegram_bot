package api

import (
	"net/http"
	"telegram-verify/go-backend/internal/matching"
	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) keywordPreview(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		ChatID  int64  `json:"chat_id"`
		Text    string `json:"text"`
		Pattern string `json:"pattern"`
		Kind    string `json:"match_type"`
		Mode    string `json:"match_mode"`
	}
	if !decode(w, r, &payload) || !s.requireChat(w, r, payload.ChatID) {
		return
	}
	if len(payload.Text) > 16000 || len(payload.Pattern) > 4096 {
		webutil.Detail(w, 400, "preview too large")
		return
	}
	matched, err := matching.Match(payload.Text, payload.Pattern, payload.Kind, payload.Mode)
	if err != nil {
		webutil.Detail(w, 400, err.Error())
		return
	}
	webutil.JSON(w, 200, map[string]any{"matched": matched, "normalized_text": matching.Normalize(payload.Text)})
}

// spamKeywordPreview tries the AI review keyword gate's list on a text: it
// reports whether, and by which pattern, the gate would match.
func (s *Server) spamKeywordPreview(w http.ResponseWriter, r *http.Request) {
	chatID, ok := pathInt64(w, r, "chatID")
	if !ok || !s.requireChat(w, r, chatID) {
		return
	}
	var payload struct {
		Text     string `json:"text"`
		Keywords string `json:"keywords"`
		Kind     string `json:"match_type"`
		Mode     string `json:"match_mode"`
	}
	if !decode(w, r, &payload) {
		return
	}
	if len(payload.Text) > 16000 || len(payload.Keywords) > 4096 {
		webutil.Detail(w, 400, "preview too large")
		return
	}
	if err := matching.ValidatePatterns(payload.Keywords, payload.Kind); err != nil {
		webutil.Detail(w, 400, err.Error())
		return
	}
	pattern, matched, err := matching.MatchAny(payload.Text, payload.Keywords, payload.Kind, payload.Mode)
	if err != nil {
		webutil.Detail(w, 400, err.Error())
		return
	}
	webutil.JSON(w, 200, map[string]any{"matched": matched, "pattern": pattern, "normalized_text": matching.Normalize(payload.Text)})
}
