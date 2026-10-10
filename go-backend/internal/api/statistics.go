package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	webutil "telegram-verify/go-backend/internal/web"
)

const moderationMetricSQL = `CASE
 WHEN action IN ('ban','ban_delete_all') THEN 'banned'
 WHEN action IN ('kick','delete_kick','delete_all_kick') THEN 'kicked'
 WHEN action='perm_mute' THEN 'perm_mute'
 WHEN action='temp_mute' THEN 'temp_mute'
 WHEN command IN ('/ban','/dban') THEN 'banned'
 WHEN command='/kick' THEN 'kicked'
 WHEN command='/mute' AND CAST(COALESCE(JSON_UNQUOTE(JSON_EXTRACT(details_json,'$.details.duration_seconds')),'0') AS SIGNED)>0 THEN 'temp_mute'
 WHEN command='/mute' THEN 'perm_mute'
 ELSE NULL END`

const moderationSuccessSQL = `((category='moderation' AND event_type='content_action' AND result='success')
 OR (category='command' AND result='success' AND (command IN ('/ban','/dban','/kick','/mute') OR event_type='report_action_clicked')))`
const aiStatusSQL = `CASE WHEN result IN ('review','uncertain') THEN 'uncertain' WHEN result IN ('clean','violation') THEN result ELSE 'error' END`

func statsRange(r *http.Request) (time.Time, time.Time, error) {
	end := time.Now().UTC()
	start := end.AddDate(0, 0, -7)
	parse := func(raw string) (time.Time, error) {
		if len(raw) == 10 {
			return time.Parse("2006-01-02", raw)
		}
		return time.Parse(time.RFC3339, raw)
	}
	var err error
	if raw := r.URL.Query().Get("date_from"); raw != "" {
		start, err = parse(raw)
		if err != nil {
			return start, end, err
		}
	}
	if raw := r.URL.Query().Get("date_to"); raw != "" {
		end, err = parse(raw)
		if err != nil {
			return start, end, err
		}
	}
	if !start.Before(end) || end.Sub(start) > 90*24*time.Hour {
		return start, end, fmt.Errorf("statistics range must be between 1 second and 90 days")
	}
	return start, end, nil
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	start, end, err := statsRange(r)
	if err != nil {
		webutil.Detail(w, 400, err.Error())
		return
	}
	scope, args, err := s.scopeForAdmin(r.Context(), currentAdmin(r), queryInt64(r, "chat_id", 0), "chat_id")
	if err != nil {
		writeAPIError(w, err)
		return
	}
	where := " WHERE created_at>=? AND created_at<?" + scope
	arguments := append([]any{start, end}, args...)
	response := emptyStats()
	response["date_from"] = start.Format(time.RFC3339)
	response["date_to"] = end.Format(time.RFC3339)
	var attempts, passed, failed int
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*),COALESCE(SUM(passed=1),0),COALESCE(SUM(passed=0),0) FROM quiz_logs"+where, arguments...).Scan(&attempts, &passed, &failed); err != nil {
		internalError(w, err)
		return
	}
	recent, err := s.store.QueryMaps(r.Context(), "SELECT user_id,chat_id,username,first_name,total,correct,passed,created_at FROM quiz_logs"+where+" ORDER BY id DESC LIMIT 20", arguments...)
	if err != nil {
		internalError(w, err)
		return
	}
	daily, err := s.store.QueryMaps(r.Context(), "SELECT DATE(created_at) AS day,COUNT(*) AS total,SUM(passed=1) AS passed FROM quiz_logs"+where+" GROUP BY DATE(created_at) ORDER BY day", arguments...)
	if err != nil {
		internalError(w, err)
		return
	}
	response["totals"] = map[string]int{"attempts": attempts, "passed": passed, "failed": failed}
	response["recent"] = recent
	response["daily"] = daily
	totals := map[string]int{"banned": 0, "kicked": 0, "perm_mute": 0, "temp_mute": 0}
	modRecent := map[string][]map[string]any{}
	modWhere := where + " AND " + moderationSuccessSQL
	aggregates, err := s.store.QueryMaps(r.Context(), "SELECT "+moderationMetricSQL+" AS metric_key,COUNT(*) AS total FROM admin_logs"+modWhere+" GROUP BY metric_key", arguments...)
	if err != nil {
		internalError(w, err)
		return
	}
	for _, item := range aggregates {
		key := stringValue(item["metric_key"])
		if _, ok := totals[key]; ok {
			totals[key] = int(telegramInt(item["total"]))
		}
	}
	for key := range totals {
		items, err := s.store.QueryMaps(r.Context(), "SELECT id,chat_id,user_id,username,first_name,actor_user_id,target_user_id,event_type,command,action,result,reason,created_at FROM admin_logs"+modWhere+" AND ("+moderationMetricSQL+")=? ORDER BY id DESC LIMIT 12", append(append([]any{}, arguments...), key)...)
		if err != nil {
			internalError(w, err)
			return
		}
		modRecent[key] = items
	}
	response["moderation"] = map[string]any{"totals": totals, "recent": modRecent}
	aiWhere := where + " AND category='ai_review' AND event_type='ai_review_completed'"
	aiTotals := map[string]int{"total": 0, "clean": 0, "violation": 0, "uncertain": 0, "error": 0}
	aiRecent := map[string][]map[string]any{}
	aggregates, err = s.store.QueryMaps(r.Context(), "SELECT "+aiStatusSQL+" AS status,COUNT(*) AS total FROM admin_logs"+aiWhere+" GROUP BY status", arguments...)
	if err != nil {
		internalError(w, err)
		return
	}
	for _, item := range aggregates {
		key := stringValue(item["status"])
		n := int(telegramInt(item["total"]))
		aiTotals[key] = n
		aiTotals["total"] += n
	}
	for _, key := range []string{"clean", "violation", "uncertain", "error"} {
		items, err := s.store.QueryMaps(r.Context(), "SELECT * FROM admin_logs"+aiWhere+" AND ("+aiStatusSQL+")=? ORDER BY id DESC LIMIT 12", append(append([]any{}, arguments...), key)...)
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
		aiRecent[key] = items
	}
	confidence := `CAST(JSON_UNQUOTE(JSON_EXTRACT(details_json,'$.confidence')) AS DECIMAL(10,4))`
	var average float64
	if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COALESCE(AVG("+confidence+"),0) FROM admin_logs"+aiWhere+" AND "+confidence+" BETWEEN 0 AND 1", arguments...).Scan(&average); err != nil {
		internalError(w, err)
		return
	}
	types, err := s.store.QueryMaps(r.Context(), `SELECT JSON_UNQUOTE(JSON_EXTRACT(details_json,'$.type_key')) AS type_key,COUNT(*) AS total FROM admin_logs`+aiWhere+` AND JSON_EXTRACT(details_json,'$.type_key') IS NOT NULL GROUP BY type_key ORDER BY total DESC`, arguments...)
	if err != nil {
		internalError(w, err)
		return
	}
	response["ai_review"] = map[string]any{"totals": aiTotals, "recent": aiRecent, "average_confidence": average, "types": types}
	webutil.JSON(w, 200, response)
}
