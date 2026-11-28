package migrate

import (
	"context"
	"os"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
)

// Migration 047 replaces templates that still hold an old default with the
// new default and leaves values an admin changed alone.
func TestMySQLRichTextDefaultsMigration(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	db, err := database.Open(ctx, config.Load())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	const chatID = int64(-1001009747001)
	cleanup := func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM group_settings WHERE chat_id=?", chatID)
		_, _ = db.ExecContext(context.Background(), "DELETE FROM message_control_settings WHERE chat_id=?", chatID)
	}
	cleanup()
	t.Cleanup(cleanup)
	old := map[string]string{
		"welcome_message":                      "你好 {username} ，请点击下方按钮进入 Mini App 进行验证！",
		"group_welcome_message":                "你好 {username} 欢迎进入 {group_name}，请在 {token_expires} 内点击下方按钮在私聊中完成身份验证，否则您将被封禁 {cooldown}。",
		"group_cooldown_message":               "{username} 您仍在冷却期，请等待 {remaining} 分钟后再申请。",
		"verification_success_group_message":   "恭喜您 {username} 验证成功，返回群组即可正常聊天。\nID: {user_id}",
		"verification_success_private_message": "恭喜您 {username} 验证成功，返回群组即可正常聊天。\nID: {user_id}",
		"verification_failure_group_message":   "{username} 验证未通过，入群申请已拒绝。\nID: {user_id}",
		"verification_failure_private_message": "{username}，您的验证未通过，请在 {cooldown} 后重新提交入群申请。\nID: {user_id}",
		"verification_timeout_group_message":   "{username} 未在规定时间内完成验证，入群申请已拒绝。\nID: {user_id}",
		"verification_timeout_private_message": "{username}，您的验证已超时，请重新提交入群申请。\nID: {user_id}",
	}
	const custom = "{nickname} 走了，拜拜"
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range old {
		exec("INSERT INTO group_settings (chat_id,`key`,value) VALUES (?,?,?)", chatID, key, value)
	}
	exec("INSERT INTO group_settings (chat_id,`key`,value) VALUES (?,'leave_notice_template',?)", chatID, custom)
	exec("INSERT INTO message_control_settings (chat_id,auto_delete_types_json,channel_whitelist_json,rate_weights_json,long_text_reply,rate_limit_reply) VALUES (?,'{}','[]','{}',?,?)",
		chatID, "已删除用户 {username} 的超长消息\nID: {user_id}\n原因：消息超过长度限制", custom)

	body, err := migrationFiles.ReadFile("migrations/047_rich_text_defaults.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range splitStatements(string(body)) {
		exec(statement)
	}
	defaults := database.DefaultSettings()
	value := func(key string) string {
		t.Helper()
		var v string
		if err := db.QueryRowContext(ctx, "SELECT value FROM group_settings WHERE chat_id=? AND `key`=?", chatID, key).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for key := range old {
		if got := value(key); got != defaults[key] {
			t.Fatalf("%s = %q, want the new default %q", key, got, defaults[key])
		}
	}
	if got := value("leave_notice_template"); got != custom {
		t.Fatalf("customized leave notice changed to %q", got)
	}
	var longText, rateLimit string
	if err := db.QueryRowContext(ctx, "SELECT long_text_reply,rate_limit_reply FROM message_control_settings WHERE chat_id=?", chatID).Scan(&longText, &rateLimit); err != nil {
		t.Fatal(err)
	}
	if longText != "🗑 <b>已删除超长消息</b>\n用户：{username}\nID: {user_id}\n原因：<i>消息超过长度限制</i>" || rateLimit != custom {
		t.Fatalf("message control replies: long=%q rate=%q", longText, rateLimit)
	}
}
