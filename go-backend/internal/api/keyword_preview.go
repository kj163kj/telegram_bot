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
