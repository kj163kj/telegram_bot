package api

import (
	"net/http"
	"telegram-verify/go-backend/internal/database"
	webutil "telegram-verify/go-backend/internal/web"
)

type bulkSettingsInput struct {
	ChatIDs         []int64         `json:"chat_ids"`
	Keys            []string        `json:"keys"`
	Versions        map[int64]int64 `json:"versions"`
	DefaultsVersion *int64          `json:"defaults_version"`
}

func (s *Server) validateBulkSettings(w http.ResponseWriter, r *http.Request, p bulkSettingsInput) bool {
	if len(p.ChatIDs) == 0 || len(p.ChatIDs) > 100 || len(p.Keys) == 0 || len(p.Keys) > 100 {
		webutil.Detail(w, 400, "请选择 1-100 个群和配置项")
		return false
	}
	allowed := map[string]bool{}
	for _, key := range database.GroupDefaultKeys() {
		allowed[key] = true
	}
	seen := map[string]bool{}
	for _, key := range p.Keys {
		if !allowed[key] || seen[key] {
			webutil.Detail(w, 400, "无效或重复的配置项")
			return false
		}
		seen[key] = true
	}
	groups := map[int64]bool{}
	for _, id := range p.ChatIDs {
		if id >= 0 || groups[id] {
			webutil.Detail(w, 400, "无效或重复的群 ID")
			return false
		}
		groups[id] = true
		if !s.requireChat(w, r, id) {
			return false
		}
		var exists int
		if err := s.store.DB().QueryRowContext(r.Context(), "SELECT COUNT(*) FROM `groups` WHERE chat_id=?", id).Scan(&exists); err != nil {
			internalError(w, err)
			return false
		}
		if exists != 1 {
			webutil.Detail(w, 404, "群不存在")
			return false
		}
	}
	return true
}

func (s *Server) previewBulkSettings(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var p bulkSettingsInput
	if !decode(w, r, &p) || !s.validateBulkSettings(w, r, p) {
		return
	}
	defaults, _, version, err := s.store.VersionedSettings(r.Context(), nil)
	if err != nil {
		internalError(w, err)
		return
	}
	items := []map[string]any{}
	for _, id := range p.ChatIDs {
		values, overrides, groupVersion, err := s.store.VersionedSettings(r.Context(), &id)
		if err != nil {
			internalError(w, err)
			return
		}
		changes := []map[string]any{}
		for _, key := range p.Keys {
			if overrides[key] {
				changes = append(changes, map[string]any{"key": key, "before": values[key], "after": defaults[key]})
			}
		}
		items = append(items, map[string]any{"chat_id": id, "version": groupVersion, "changes": changes})
	}
	webutil.JSON(w, 200, map[string]any{"defaults_version": version, "items": items})
}

func (s *Server) applyBulkSettings(w http.ResponseWriter, r *http.Request) {
	if !requireSuper(w, r) {
		return
	}
	var p bulkSettingsInput
	if !decode(w, r, &p) || !s.validateBulkSettings(w, r, p) {
		return
	}
	if p.DefaultsVersion == nil || len(p.Versions) != len(p.ChatIDs) {
		webutil.Detail(w, 400, "先预览差异并提交对应版本")
		return
	}
	validateChannels := touchesChannel(nil, p.Keys)
	if validateChannels {
		release, ok := s.lockChannels(w, r)
		if !ok {
			return
		}
		defer release()
	}
	for _, id := range p.ChatIDs {
		if _, ok := p.Versions[id]; !ok {
			webutil.Detail(w, 400, "缺少群版本")
			return
		}
		if !validateChannels {
			continue
		}
		if err := s.validateChannelPatch(r.Context(), &id, nil, p.Keys); err != nil {
			webutil.Detail(w, 400, err.Error())
			return
		}
	}
	if err := s.store.RestoreGroupsAtVersion(r.Context(), p.Versions, *p.DefaultsVersion, p.Keys); err != nil {
		configurationError(w, err)
		return
	}
	webutil.JSON(w, 200, map[string]any{"success": true})
}
