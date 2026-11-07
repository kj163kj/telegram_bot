package api

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"telegram-verify/go-backend/internal/auth"
	"telegram-verify/go-backend/internal/verification"
	webutil "telegram-verify/go-backend/internal/web"
)

func (s *Server) logs(w http.ResponseWriter, r *http.Request) {
	admin := currentAdmin(r)
	query := r.URL.Query()
	chatText := query.Get("chat_id")
	var selectedChatID *int64
	if admin.Role != "super_admin" && chatText == "" {
		webutil.Detail(w, http.StatusForbidden, "普通管理员查看日志时必须选择授权群组")
		return
	}
	if chatText != "" {
		chatID, err := strconv.ParseInt(chatText, 10, 64)
		if err != nil {
			webutil.Detail(w, http.StatusBadRequest, "Invalid chat_id")
			return
		}
		if !s.requireChat(w, r, chatID) {
			return
		}
		selectedChatID = &chatID
	}

	where := make([]string, 0)
	args := make([]any, 0)
	add := func(condition string, value any) {
		where = append(where, condition)
		args = append(args, value)
	}
	if selectedChatID != nil {
		add("chat_id = ?", *selectedChatID)
	}
	category := query.Get("category")
	if map[string]bool{"verification": true, "keyword": true, "command": true, "ai_review": true}[category] {
		add("category = ?", category)
	}
	for _, key := range []string{"user_id", "actor_user_id", "target_user_id", "keyword_rule_id"} {
		if value := query.Get(key); value != "" {
			if number, err := strconv.ParseInt(value, 10, 64); err == nil {
				add(key+" = ?", number)
			}
		}
	}
	for _, key := range []string{"event_type", "command", "action", "result"} {
		if value := strings.TrimSpace(query.Get(key)); value != "" {
			add(key+" = ?", value)
		}
	}
	if value := query.Get("date_from"); value != "" {
		add("created_at >= ?", value)
	}
	if value := query.Get("date_to"); value != "" {
		add("created_at <= ?", value)
	}
	if value := strings.TrimSpace(query.Get("ai_type_key")); value != "" {
		add("JSON_UNQUOTE("+aiTypeSQL+") = ?", value)
	}
	if value := strings.TrimSpace(query.Get("q")); value != "" {
		pattern := "%" + value + "%"
		where = append(where, "(username LIKE ? OR first_name LIKE ? OR command LIKE ? OR keyword_pattern LIKE ? OR action LIKE ? OR result LIKE ? OR reason LIKE ? OR message_text LIKE ? OR details_json LIKE ?)")
		for index := 0; index < 9; index++ {
			args = append(args, pattern)
		}
	}
	if value := query.Get("confidence_min"); value != "" {
		number, _ := strconv.ParseFloat(value, 64)
		if number < 0 {
			number = 0
		}
		if number > 1 {
			number = 1
		}
		add("CAST(COALESCE(JSON_UNQUOTE("+aiConfidenceSQL+"), '0') AS DECIMAL(10, 4)) >= ?", number)
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}
	page := maxInt(queryInt(r, "page", 1), 1)
	pageSize := minInt(maxInt(queryInt(r, "page_size", 30), 1), 100)
	var total int
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM admin_logs"+whereSQL, args...).Scan(&total); err != nil {
		internalError(w, err)
		return
	}
	listArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	items, err := s.store.QueryMaps(r.Context(), "SELECT * FROM admin_logs"+whereSQL+" ORDER BY id DESC LIMIT ? OFFSET ?", listArgs...)
	if err != nil {
		internalError(w, err)
		return
	}
	for _, item := range items {
		item["details"] = decodeLogDetails(stringValue(item["details_json"]))
		delete(item, "details_json")
	}
	pages := 1
	if total > 0 {
		pages = int(math.Ceil(float64(total) / float64(pageSize)))
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items, "page": page, "page_size": pageSize, "total": total, "pages": pages})
}

func (s *Server) scopeForAdmin(ctx context.Context, admin auth.Admin, requested int64, column string) (string, []any, error) {
	allowed, err := s.authorizedChatIDs(ctx, admin)
	if err != nil {
		return "", nil, err
	}
	if requested != 0 {
		ok, err := s.chatAuthorization(ctx, admin, requested)
		if err != nil {
			return "", nil, err
		}
		if !ok {
			return "", nil, webutil.Error{Status: http.StatusForbidden, Detail: "Group access denied"}
		}
		allowed = []int64{requested}
	}
	if allowed == nil {
		return "", nil, nil
	}
	if len(allowed) == 0 {
		return " AND 1 = 0", nil, nil
	}
	args := make([]any, 0, len(allowed))
	for _, id := range allowed {
		args = append(args, id)
	}
	return " AND " + column + " IN (" + placeholders(len(allowed)) + ")", args, nil
}

func emptyStats() map[string]any {
	moderationTotals := map[string]int{"banned": 0, "kicked": 0, "perm_mute": 0, "temp_mute": 0}
	moderationRecent := map[string][]any{"banned": {}, "kicked": {}, "perm_mute": {}, "temp_mute": {}}
	aiTotals := map[string]int{"total": 0, "clean": 0, "violation": 0, "uncertain": 0, "error": 0}
	aiRecent := map[string][]any{"clean": {}, "violation": {}, "uncertain": {}, "error": {}}
	return map[string]any{
		"totals": map[string]int{"attempts": 0, "passed": 0, "failed": 0}, "recent": []any{}, "daily": []any{},
		"moderation": map[string]any{"totals": moderationTotals, "recent": moderationRecent},
		"ai_review":  map[string]any{"totals": aiTotals, "average_confidence": 0, "recent": aiRecent, "types": []any{}},
	}
}

func (s *Server) pending(w http.ResponseWriter, r *http.Request) {
	scope, args, err := s.scopeForAdmin(r.Context(), currentAdmin(r), 0, "qt.chat_id")
	if err != nil {
		writeAPIError(w, err)
		return
	}
	if scope == " AND 1 = 0" {
		webutil.JSON(w, http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	items, err := s.store.QueryMaps(r.Context(), `
SELECT qt.token,qt.user_id,qt.chat_id,COALESCE(g.title,qt.chat_id) AS group_title,qt.username,qt.first_name,
       qt.expires_at,qt.created_at,qt.join_request_query_id,qt.verification_mode,
       GREATEST(TIMESTAMPDIFF(SECOND,NOW(),qt.expires_at),0) AS remaining_seconds
FROM quiz_tokens qt LEFT JOIN `+"`groups`"+` g ON g.chat_id=qt.chat_id
WHERE qt.used=0 AND qt.expires_at>NOW()`+scope+` ORDER BY qt.created_at DESC`, args...)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items})
}

type approveRequest struct {
	ChatID int64   `json:"chat_id"`
	Token  *string `json:"token"`
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) { s.manualResolve(w, r, "approve") }
func (s *Server) decline(w http.ResponseWriter, r *http.Request) { s.manualResolve(w, r, "decline") }

func (s *Server) manualResolve(w http.ResponseWriter, r *http.Request, action string) {
	userID, ok := pathInt64(w, r, "userID")
	if !ok {
		return
	}
	var payload approveRequest
	if !decode(w, r, &payload) || !s.requireChat(w, r, payload.ChatID) {
		return
	}
	query := `SELECT token,user_id,chat_id,COALESCE(join_request_query_id,''),COALESCE(tg_user_chat_id,0),COALESCE(group_message_id,0),COALESCE(private_message_id,0),COALESCE(turnstile_verified,0),COALESCE(human_verification_completed,0),COALESCE(channel_join_verified,0),COALESCE(telegram_init_data_hash,''),COALESCE(verification_mode,'full_quiz'),COALESCE(username,''),COALESCE(first_name,''),COALESCE(used,0),expires_at FROM quiz_tokens WHERE user_id=? AND chat_id=? AND used=0`
	release, lockErr := verification.Lock(r.Context(), s.store.DB(), payload.ChatID, userID)
	if lockErr != nil {
		writeAPIError(w, lockErr)
		return
	}
	defer release()
	args := []any{userID, payload.ChatID}
	if payload.Token != nil && *payload.Token != "" {
		query += " AND token=?"
		args = append(args, *payload.Token)
	}
	query += " ORDER BY created_at DESC LIMIT 1"
	token := quizToken{}
	var turnstile, human, channel, used int
	err := s.store.DB().QueryRowContext(r.Context(), query, args...).Scan(&token.Token, &token.UserID, &token.ChatID, &token.JoinRequestQueryID, &token.TGUserChatID, &token.GroupMessageID, &token.PrivateMessageID, &turnstile, &human, &channel, &token.TelegramInitDataHash, &token.VerificationMode, &token.Username, &token.FirstName, &used, &token.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		webutil.Detail(w, http.StatusNotFound, "Pending verification not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	if err := s.resolveJoin(verification.WithManualApproval(r.Context()), &token, action); err != nil {
		internalError(w, err)
		return
	}
	_ = s.logEvent(r.Context(), "verification", "manual_"+action, &token, map[string]any{"action": action, "result": action + "d"})
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}
