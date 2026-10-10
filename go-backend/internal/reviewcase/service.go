package reviewcase

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"telegram-verify/go-backend/internal/database"
)

var ErrConflict = errors.New("工单已被认领或已有处理决定")

type Actor struct {
	Kind string
	ID   int64
}
type Decision struct {
	Status     string `json:"status"`
	Resolution string `json:"resolution"`
	Action     string `json:"action"`
	Minutes    int    `json:"minutes"`
}

func Validate(d Decision) error {
	if d.Status != "resolved" && d.Status != "rejected" {
		return fmt.Errorf("invalid resolution status")
	}
	if len(d.Resolution) > 4096 {
		return fmt.Errorf("resolution too long")
	}
	valid := map[string]bool{"none": true, "warn": true, "temp_mute": true, "perm_mute": true, "ban": true, "kick": true, "delete": true, "delete_kick": true, "unmute": true, "unban": true,"unwarn":true}
	if !valid[d.Action] || d.Status == "rejected" && d.Action != "none" {
		return fmt.Errorf("invalid review action")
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

func Release(ctx context.Context,db *database.DB,id int64,actor Actor)error{
 result,err:=db.ExecContext(ctx,"UPDATE moderation_reviews SET status='pending',assigned_to=NULL WHERE id=? AND status='in_progress' AND assigned_kind=? AND assigned_to=? AND decision_json IS NULL",id,actor.Kind,actor.ID);if err!=nil{return err};count,err:=result.RowsAffected();if err!=nil{return err};if count!=1{return ErrConflict};return nil
}

func Submit(ctx context.Context, db *database.DB, id int64, actor Actor, d Decision) error {
	if err := Validate(d); err != nil {
		return err
	}
	return db.InTx(ctx, func(tx *sql.Tx) error {
		var status, kind string
		var assigned sql.NullInt64
		var existing []byte
		if err := tx.QueryRowContext(ctx, "SELECT status,assigned_kind,assigned_to,decision_json FROM moderation_reviews WHERE id=? FOR UPDATE", id).Scan(&status, &kind, &assigned, &existing); err != nil {
			return err
		}
		if status != "pending" && status != "in_progress" || assigned.Valid && (kind != actor.Kind || assigned.Int64 != actor.ID) || len(existing) > 0 {
			return ErrConflict
		}
		raw, err := json.Marshal(d)
		if err != nil {
			return err
		}
		if d.Action == "none" {
			_, err = tx.ExecContext(ctx, "UPDATE moderation_reviews SET status=?,resolution=?,assigned_kind=?,assigned_to=?,decision_json=?,decision_status='done' WHERE id=?", d.Status, d.Resolution, actor.Kind, actor.ID, string(raw), id)
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE moderation_reviews SET status='in_progress',resolution=?,assigned_kind=?,assigned_to=?,decision_json=?,decision_status='pending',decision_retry_at=UTC_TIMESTAMP() WHERE id=?", d.Resolution, actor.Kind, actor.ID, string(raw), id)
		}
		return err
	})
}
