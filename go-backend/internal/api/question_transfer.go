package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"

	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) exportQuestions(w http.ResponseWriter, r *http.Request) {
	chatID := queryInt64(r, "chat_id", 0)
	if !s.requireChat(w, r, chatID) {
		return
	}
	items, err := s.store.QueryMaps(r.Context(), "SELECT * FROM questions WHERE chat_id=? ORDER BY id LIMIT 5001", chatID)
	if err != nil {
		internalError(w, err)
		return
	}
	if len(items) > 5000 {
		webutil.Detail(w, http.StatusBadRequest, "export limit is 5000 questions")
		return
	}
	for _, item := range items {
		serializeQuestion(item)
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items, "chat_id": chatID})
}

func (s *Server) importQuestions(w http.ResponseWriter, r *http.Request) {
	var p struct {
		ChatID int64           `json:"chat_id"`
		Items  []questionInput `json:"items"`
		DryRun *bool           `json:"dry_run"`
	}
	if !decode(w, r, &p) || !s.requireChat(w, r, p.ChatID) {
		return
	}
	if len(p.Items) < 1 || len(p.Items) > 5000 {
		webutil.Detail(w, http.StatusBadRequest, "import requires 1 to 5000 questions")
		return
	}
	for i := range p.Items {
		options, err := validateQuestion(p.Items[i])
		if err != nil {
			webutil.Detail(w, http.StatusBadRequest, fmt.Sprintf("question %d: %v", i+1, err))
			return
		}
		p.Items[i].Content = strings.TrimSpace(p.Items[i].Content)
		p.Items[i].Options = options
	}
	if p.DryRun == nil || *p.DryRun {
		webutil.JSON(w, http.StatusOK, map[string]any{"valid": true, "count": len(p.Items)})
		return
	}
	err := s.store.DB().InTx(r.Context(), func(tx *sql.Tx) error {
		for _, item := range p.Items {
			legacy := legacyOptions(item.Options)
			_, err := tx.ExecContext(r.Context(), `INSERT INTO questions (chat_id,content,option_a,option_b,option_c,option_d,answer,options_json,answer_index,active) VALUES (?,?,?,?,?,?,?,?,?,?)`, p.ChatID, item.Content, legacy[0], legacy[1], legacy[2], legacy[3], optionLabel(item.AnswerIndex), mustJSON(item.Options), item.AnswerIndex, boolInt(item.Active != 0))
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true, "count": len(p.Items)})
}
