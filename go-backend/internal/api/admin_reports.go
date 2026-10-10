package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	if admin.Role != "super_admin" && chatText == "" {
		webutil.Detail(w, http.StatusForbidden, "普通管理员查看日志时必须选择授权群组")
		return
	}
	if chatText != "" {
		chatID, _ := strconv.ParseInt(chatText, 10, 64)
		if !s.requireChat(w, r, chatID) {
			return
		}
	}

	where := make([]string, 0)
	args := make([]any, 0)
	add := func(condition string, value any) {
		where = append(where, condition)
		args = append(args, value)
	}
	category := query.Get("category")
	if map[string]bool{"verification": true, "keyword": true, "command": true, "ai_review": true}[category] {
		add("category = ?", category)
	}
	for _, key := range []string{"chat_id", "user_id", "actor_user_id", "target_user_id", "keyword_rule_id"} {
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
		add("JSON_UNQUOTE(JSON_EXTRACT(details_json, '$.type_key')) = ?", value)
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
		add("CAST(COALESCE(JSON_UNQUOTE(JSON_EXTRACT(details_json, '$.confidence')), '0') AS DECIMAL(10, 4)) >= ?", number)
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
		details := map[string]any{}
		_ = json.Unmarshal([]byte(stringValue(item["details_json"])), &details)
		item["details"] = details
		delete(item, "details_json")
	}
	pages := 1
	if total > 0 {
		pages = int(math.Ceil(float64(total) / float64(pageSize)))
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items, "page": page, "page_size": pageSize, "total": total, "pages": pages})
}

func (s *Server) scopeForAdmin(ctx context.Context, admin auth.Admin, requested int64, column string) (string, []any, error) {
	allowed, err := s.store.AllowedChatIDs(ctx, admin)
	if err != nil {
		return "", nil, err
	}
	if requested != 0 {
		ok, err := s.store.CanAccessChat(ctx, admin, requested)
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

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	admin := currentAdmin(r)
	requested := queryInt64(r, "chat_id", 0)
	scope, args, err := s.scopeForAdmin(r.Context(), admin, requested, "chat_id")
	if err != nil {
		writeAPIError(w, err)
		return
	}
	if scope == " AND 1 = 0" {
		webutil.JSON(w, http.StatusOK, emptyStats())
		return
	}
	var attempts, passed, failed int
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*), COALESCE(SUM(passed=1),0), COALESCE(SUM(passed=0),0) FROM quiz_logs WHERE 1=1"+scope, args...).Scan(&attempts, &passed, &failed); err != nil {
		internalError(w, err)
		return
	}
	qScope, qArgs, _ := s.scopeForAdmin(r.Context(), admin, requested, "q.chat_id")
	recent, err := s.store.QueryMaps(r.Context(), `SELECT q.user_id,q.chat_id,COALESCE(g.title,q.chat_id) AS group_title,q.username,q.first_name,q.total,q.correct,q.passed,q.created_at FROM quiz_logs q LEFT JOIN `+"`groups`"+` g ON g.chat_id=q.chat_id WHERE 1=1`+qScope+` ORDER BY q.id DESC LIMIT 20`, qArgs...)
	if err != nil {
		internalError(w, err)
		return
	}
	daily, err := s.store.QueryMaps(r.Context(), "SELECT DATE(created_at) AS day,COUNT(*) AS total,SUM(passed=1) AS passed FROM quiz_logs WHERE created_at>=DATE_SUB(NOW(),INTERVAL 7 DAY)"+scope+" GROUP BY DATE(created_at) ORDER BY day", args...)
	if err != nil {
		internalError(w, err)
		return
	}
	lScope, lArgs, _ := s.scopeForAdmin(r.Context(), admin, requested, "l.chat_id")
	moderationCase := `CASE
WHEN ((l.result='success' AND l.command IN ('/ban','/dban')) OR (l.result='threshold_action_applied' AND l.action='ban')) THEN 'banned'
WHEN ((l.result='success' AND l.command='/kick') OR (l.result='threshold_action_applied' AND l.action='kick') OR (l.event_type='report_action_clicked' AND l.result='success' AND l.action IN ('delete_kick','delete_all_kick'))) THEN 'kicked'
WHEN l.action='perm_mute' AND l.result IN ('success','threshold_action_applied') THEN 'perm_mute'
WHEN l.action='temp_mute' AND l.result IN ('success','threshold_action_applied') THEN 'temp_mute' ELSE NULL END`
	moderationRows, err := s.store.QueryMaps(r.Context(), "SELECT l.id,l.chat_id,l.user_id,l.username,l.first_name,l.actor_user_id,l.target_user_id,l.event_type,l.command,l.action,l.result,l.reason,l.created_at,"+moderationCase+" AS metric_key FROM admin_logs l WHERE l.category='command'"+lScope+" ORDER BY l.id DESC LIMIT 200", lArgs...)
	if err != nil {
		internalError(w, err)
		return
	}
	moderationTotals := map[string]int{"banned": 0, "kicked": 0, "perm_mute": 0, "temp_mute": 0}
	moderationRecent := map[string][]map[string]any{"banned": {}, "kicked": {}, "perm_mute": {}, "temp_mute": {}}
	for _, item := range moderationRows {
		key := stringValue(item["metric_key"])
		if _, ok := moderationTotals[key]; !ok {
			continue
		}
		moderationTotals[key]++
		if len(moderationRecent[key]) < 12 {
			delete(item, "metric_key")
			moderationRecent[key] = append(moderationRecent[key], item)
		}
	}
	aiRows, err := s.store.QueryMaps(r.Context(), "SELECT l.id,l.chat_id,l.user_id,l.username,l.first_name,l.target_user_id,l.event_type,l.action,l.result,l.reason,l.message_text,l.details_json,l.created_at FROM admin_logs l WHERE l.category='ai_review'"+lScope+" ORDER BY l.id DESC LIMIT 200", lArgs...)
	if err != nil {
		internalError(w, err)
		return
	}
	aiTotals := map[string]int{"total": len(aiRows), "clean": 0, "violation": 0, "uncertain": 0, "error": 0}
	aiRecent := map[string][]map[string]any{"clean": {}, "violation": {}, "uncertain": {}, "error": {}}
	types := map[string]map[string]any{}
	confidenceTotal := 0.0
	confidenceCount := 0
	for _, item := range aiRows {
		status := stringDefault(item["result"], "error")
		if _, ok := aiRecent[status]; !ok {
			status = "error"
		}
		aiTotals[status]++
		details := map[string]any{}
		_ = json.Unmarshal([]byte(stringValue(item["details_json"])), &details)
		delete(item, "details_json")
		item["details"] = details
		if len(aiRecent[status]) < 12 {
			aiRecent[status] = append(aiRecent[status], item)
		}
		if status == "violation" || status == "uncertain" {
			confidence, _ := strconv.ParseFloat(fmt.Sprint(details["confidence"]), 64)
			confidenceTotal += confidence
			confidenceCount++
			key := stringValue(details["type_key"])
			if key != "" {
				entry := types[key]
				if entry == nil {
					entry = map[string]any{"type_key": key, "type_label": stringValue(details["type_label"]), "total": 0}
					types[key] = entry
				}
				entry["total"] = entry["total"].(int) + 1
			}
		}
	}
	typeItems := make([]map[string]any, 0, len(types))
	for _, item := range types {
		typeItems = append(typeItems, item)
	}
	average := 0.0
	if confidenceCount > 0 {
		average = confidenceTotal / float64(confidenceCount)
	}
	webutil.JSON(w, http.StatusOK, map[string]any{
		"totals": map[string]int{"attempts": attempts, "passed": passed, "failed": failed}, "recent": recent, "daily": daily,
		"moderation": map[string]any{"totals": moderationTotals, "recent": moderationRecent},
		"ai_review":  map[string]any{"totals": aiTotals, "average_confidence": average, "recent": aiRecent, "types": typeItems},
	})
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
	if err := s.resolveJoin(r.Context(), &token, action); err != nil {
		internalError(w, err)
		return
	}
	if action == "approve" {
		_, _ = s.store.DB().Exec(r.Context(), "DELETE FROM verification_cooldowns WHERE user_id=? AND chat_id=?", userID, payload.ChatID)
	}
	_ = s.deleteVerificationMessage(r.Context(), &token)
	_ = s.logEvent(r.Context(), "verification", "manual_"+action, &token, map[string]any{"action": action, "result": action + "d"})
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}
