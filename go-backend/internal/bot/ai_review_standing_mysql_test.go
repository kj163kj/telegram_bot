package bot

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/reviewcase"
)

// A confident AI violation by a sender who is already banned only removes
// the message; an admin or an unconfirmed sender gets a ticket that says
// which one it is.
func TestMySQLAIViolationBySenderWhoCannotBePunished(t *testing.T) {
	f := newEdgeFixture(t, -1001009749002)

	f.set("kicked", false)
	f.handle(Update{Message: f.message(201, "banned sender advert: cheap cloud accounts, contact me")})
	f.process()
	if f.calls("deleteMessage") != 1 || f.calls("restrictChatMember") != 0 || f.calls("banChatMember") != 0 || f.calls("unbanChatMember") != 0 {
		t.Fatalf("banned sender: delete=%d restrict=%d ban=%d unban=%d, want only the deletion", f.calls("deleteMessage"), f.calls("restrictChatMember"), f.calls("banChatMember"), f.calls("unbanChatMember"))
	}
	if n := f.count("SELECT COUNT(*) FROM moderation_reviews WHERE chat_id=? AND message_id=201", f.chatID); n != 0 {
		t.Fatalf("banned sender opened %d tickets", n)
	}
	if n := f.count("SELECT COUNT(*) FROM admin_logs WHERE chat_id=? AND JSON_EXTRACT(details_json,'$.details.sender_already_banned')=true", f.chatID); n != 1 {
		t.Fatalf("already-banned outcome logged %d times, want 1", n)
	}

	reason := func(messageID int64) (string, string) {
		t.Helper()
		var raw string
		if err := f.db.QueryRowContext(f.ctx, "SELECT result_json FROM moderation_reviews WHERE chat_id=? AND message_id=?", f.chatID, messageID).Scan(&raw); err != nil {
			t.Fatalf("no ticket for message %d: %v", messageID, err)
		}
		var result map[string]any
		_ = json.Unmarshal([]byte(raw), &result)
		return stringValue(result["review_reason"]), stringValue(result["member_lookup_error"])
	}
	f.set("administrator", false)
	f.handle(Update{Message: f.message(202, "admin sender advert: cheap cloud accounts, contact me")})
	f.process()
	if got, _ := reason(202); got != reviewSenderAdmin || f.calls("deleteMessage") != 0 {
		t.Fatalf("admin sender: reason=%q deletes=%d, want %q and no deletion", got, f.calls("deleteMessage"), reviewSenderAdmin)
	}
	f.set("error", false)
	f.handle(Update{Message: f.message(203, "unknown sender advert: cheap cloud accounts, contact me")})
	f.process()
	if got, lookup := reason(203); got != reviewMemberUnknown || !strings.Contains(lookup, "PARTICIPANT_ID_INVALID") {
		t.Fatalf("unconfirmed sender: reason=%q lookup error=%q", got, lookup)
	}
	if reviewReasonLabel(reviewSenderAdmin) == reviewReasonLabel(reviewMemberUnknown) {
		t.Fatal("admin and unconfirmed senders share one label")
	}
}

// Ticket decisions: on a banned member the message is removed (already gone
// counts as done) and the kick is skipped, since a kick would lift the ban;
// 判为正常 closes a ticket about an admin; a penalty on an admin is refused
// with a clear reason.
func TestMySQLReviewDecisionOnBannedOrAdminTarget(t *testing.T) {
	f := newEdgeFixture(t, -1001009749003)
	ticket := func(messageID, userID int64) int64 {
		t.Helper()
		version := fmt.Sprintf("edges-v%d-%d", messageID, time.Now().UnixNano())
		f.exec("INSERT INTO message_versions (chat_id,message_id,update_id,event_key) VALUES (?,?,1,?) ON DUPLICATE KEY UPDATE event_key=VALUES(event_key)", f.chatID, messageID, version)
		result, err := f.db.ExecContext(f.ctx, "INSERT INTO moderation_reviews (event_key,chat_id,user_id,message_id,evidence,result_json,evidence_version) VALUES (?,?,?,?,'广告','{\"status\":\"violation\",\"type_key\":\"ad\",\"confidence\":0.98}',?)", version+"-ticket", f.chatID, userID, messageID, version)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := result.LastInsertId()
		return id
	}
	decide := func(id int64, decision reviewcase.Decision) (status, decisionStatus, decisionError, resolution string) {
		t.Helper()
		if err := reviewcase.Submit(f.ctx, f.db, id, reviewcase.Actor{Kind: "telegram", ID: f.admin}, decision); err != nil {
			t.Fatal(err)
		}
		if err := f.runtime.processReviewDecisions(f.ctx); err != nil {
			t.Fatal(err)
		}
		if err := f.db.QueryRowContext(f.ctx, "SELECT status,decision_status,COALESCE(decision_error,''),COALESCE(resolution,'') FROM moderation_reviews WHERE id=?", id).Scan(&status, &decisionStatus, &decisionError, &resolution); err != nil {
			t.Fatal(err)
		}
		return
	}

	f.set("kicked", true)
	status, decisionStatus, decisionError, resolution := decide(ticket(301, f.member), reviewcase.Decision{Status: "resolved", Action: "delete_kick", Resolution: "管理员确认"})
	if status != "resolved" || decisionStatus != "done" || !strings.Contains(resolution, "未重复处罚") {
		t.Fatalf("banned target: status=%s decision=%s error=%q resolution=%q", status, decisionStatus, decisionError, resolution)
	}
	if f.calls("deleteMessage") != 1 || f.calls("banChatMember") != 0 || f.calls("unbanChatMember") != 0 || f.calls("restrictChatMember") != 0 {
		t.Fatalf("banned target: delete=%d ban=%d unban=%d restrict=%d, want only the deletion attempt", f.calls("deleteMessage"), f.calls("banChatMember"), f.calls("unbanChatMember"), f.calls("restrictChatMember"))
	}

	f.set("member", false)
	if status, decisionStatus, decisionError, _ := decide(ticket(302, f.otherAdmin), reviewcase.Decision{Status: "rejected", Action: "none", Resolution: "正常"}); status != "rejected" || decisionStatus != "done" {
		t.Fatalf("判为正常 on an admin: status=%s decision=%s error=%q", status, decisionStatus, decisionError)
	}
	if _, decisionStatus, decisionError, _ := decide(ticket(303, f.otherAdmin), reviewcase.Decision{Status: "resolved", Action: "delete_kick", Resolution: "管理员确认"}); decisionStatus != "failed" || !strings.Contains(decisionError, "目标是群管理员") {
		t.Fatalf("penalty on an admin: decision=%s error=%q", decisionStatus, decisionError)
	}
	if f.calls("deleteMessage") != 0 || f.calls("banChatMember") != 0 {
		t.Fatal("a decision on an admin touched the member or the message")
	}
}
