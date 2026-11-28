package reviewcase

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"telegram-verify/go-backend/internal/aireuse"
	"telegram-verify/go-backend/internal/database"
)

var ErrConflict = errors.New("工单已被认领或已有处理决定")

func EventKey(id int64, generation int) string {
	if generation == 0 {
		return fmt.Sprintf("review:%d", id)
	}
	return fmt.Sprintf("review:%d:%d", id, generation)
}

type Actor struct {
	Kind string
	ID   int64
}
type Decision struct {
	Status     string `json:"status"`
	Resolution string `json:"resolution"`
	Action     string `json:"action"`
	Minutes    int    `json:"minutes"`
	// DeleteMessage also deletes the reviewed message before a punishment,
	// as an automatic AI decision does.
	DeleteMessage bool `json:"delete_message,omitempty"`
}

// punishments may be combined with deleting the reviewed message.
var punishments = map[string]bool{"warn": true, "temp_mute": true, "perm_mute": true, "ban": true, "kick": true, "ban_delete_all": true}

func Validate(d Decision) error {
	if d.Status != "resolved" && d.Status != "rejected" {
		return fmt.Errorf("invalid resolution status")
	}
	if len(d.Resolution) > 4096 {
		return fmt.Errorf("resolution too long")
	}
	valid := map[string]bool{"none": true, "warn": true, "temp_mute": true, "perm_mute": true, "ban": true, "kick": true, "ban_delete_all": true, "delete": true, "delete_kick": true, "unmute": true, "unban": true, "unwarn": true}
	if !valid[d.Action] || d.Status == "rejected" && d.Action != "none" {
		return fmt.Errorf("invalid review action")
	}
	if d.DeleteMessage && !punishments[d.Action] {
		return fmt.Errorf("delete_message only combines with a punishment")
	}
	if d.Action == "temp_mute" && (d.Minutes < 1 || d.Minutes > 43200) {
		return fmt.Errorf("temporary restriction must last 1-43200 minutes")
	}
	return nil
}

func Claim(ctx context.Context, db *database.DB, id int64, actor Actor) error {
	result, err := db.ExecContext(ctx, "UPDATE moderation_reviews SET status='in_progress',assigned_kind=?,assigned_to=? WHERE id=? AND status='pending' AND assigned_to IS NULL AND decision_json IS NULL", actor.Kind, actor.ID, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func Release(ctx context.Context, db *database.DB, id int64, actor Actor) error {
	result, err := db.ExecContext(ctx, "UPDATE moderation_reviews SET status='pending',assigned_to=NULL WHERE id=? AND status='in_progress' AND assigned_kind=? AND assigned_to=? AND decision_json IS NULL", id, actor.Kind, actor.ID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrConflict
	}
	return nil
}

func Submit(ctx context.Context, db *database.DB, id int64, actor Actor, d Decision) error {
	if err := Validate(d); err != nil {
		return err
	}
	return db.InTx(ctx, func(tx *sql.Tx) error {
		var status, kind, source, evidence string
		var chatID int64
		var assigned sql.NullInt64
		var existing []byte
		if err := tx.QueryRowContext(ctx, "SELECT status,assigned_kind,assigned_to,decision_json,source,evidence,chat_id FROM moderation_reviews WHERE id=? FOR UPDATE", id).Scan(&status, &kind, &assigned, &existing, &source, &evidence, &chatID); err != nil {
			return err
		}
		if status != "pending" && status != "in_progress" || assigned.Valid && (kind != actor.Kind || assigned.Int64 != actor.ID) || len(existing) > 0 {
			return ErrConflict
		}
		raw, err := json.Marshal(d)
		if err != nil {
			return err
		}
		// A person rejected the AI's flag: identical messages must not keep
		// reusing that verdict.
		if d.Status == "rejected" && source == "ai" && evidence != "" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM ai_verdict_cache WHERE chat_id=? AND content_hash=?", chatID, aireuse.ContentHash(evidence)); err != nil {
				return err
			}
		}
		if d.Action == "none" {
			_, err = tx.ExecContext(ctx, "UPDATE moderation_reviews SET status=?,resolution=?,assigned_kind=?,assigned_to=?,decision_json=?,decision_status='done' WHERE id=?", d.Status, d.Resolution, actor.Kind, actor.ID, string(raw), id)
			if err == nil {
				err = NotifyReporters(ctx, tx, id, d.Resolution)
			}
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE moderation_reviews SET status='in_progress',resolution=?,assigned_kind=?,assigned_to=?,decision_json=?,decision_status='pending',decision_retry_at=UTC_TIMESTAMP() WHERE id=?", d.Resolution, actor.Kind, actor.ID, string(raw), id)
		}
		return err
	})
}

func NotifyReporters(ctx context.Context, tx *sql.Tx, id int64, resolution string) error {
	var chatID int64
	if err := tx.QueryRowContext(ctx, "SELECT chat_id FROM moderation_reviews WHERE id=?", id).Scan(&chatID); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT user_id FROM review_reporters WHERE review_id=?", id)
	if err != nil {
		return err
	}
	var users []int64
	for rows.Next() {
		var user int64
		if err := rows.Scan(&user); err != nil {
			rows.Close()
			return err
		}
		users = append(users, user)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, user := range users {
		payload, err := json.Marshal(map[string]any{"chat_id": user, "text": fmt.Sprintf("✅ <b>工单 #%d 已处理</b>\n<blockquote>%s</blockquote>", id, html.EscapeString(resolution)), "parse_mode": "HTML"})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT IGNORE INTO notification_outbox (event_key,chat_id,payload_json) VALUES (?,?,?)", fmt.Sprintf("review:%d:reporter:%d", id, user), chatID, string(payload)); err != nil {
			return err
		}
	}
	return nil
}
