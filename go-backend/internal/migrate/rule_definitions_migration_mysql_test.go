package migrate

import "testing"

// Migration 043 replaces untouched default rule definitions only.
func TestMySQLRuleDefinitionMigrationKeepsEditedRules(t *testing.T) {
	ctx, conn := migrationTestConnection(t)
	if _, err := conn.ExecContext(ctx, "CREATE TEMPORARY TABLE spam_filter_rules (id BIGINT AUTO_INCREMENT PRIMARY KEY, chat_id BIGINT NOT NULL, type_key VARCHAR(64) NOT NULL, prompt TEXT NOT NULL, version BIGINT NOT NULL DEFAULT 1) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"); err != nil {
		t.Fatal(err)
	}
	const oldAd = "Commercial advertising, product/service promotion, repeated marketing copy, contact diversion, or unsolicited sales pitch."
	const custom = "Only flag messages selling VPN accounts."
	for _, row := range [][]any{{-1, "ad", oldAd}, {-2, "ad", custom}, {-1, "unknown", oldAd}} {
		if _, err := conn.ExecContext(ctx, "INSERT INTO spam_filter_rules (chat_id,type_key,prompt) VALUES (?,?,?)", row...); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyPending(ctx, conn, []migration{temporaryMigration(t, 43)}); err != nil {
		t.Fatal(err)
	}
	check := func(chatID int64, typeKey, wantPrompt string, wantVersion int) {
		t.Helper()
		var prompt string
		var version int
		if err := conn.QueryRowContext(ctx, "SELECT prompt,version FROM spam_filter_rules WHERE chat_id=? AND type_key=?", chatID, typeKey).Scan(&prompt, &version); err != nil {
			t.Fatal(err)
		}
		if prompt != wantPrompt || version != wantVersion {
			t.Errorf("chat %d %s: prompt=%q version=%d, want %q %d", chatID, typeKey, prompt, version, wantPrompt, wantVersion)
		}
	}
	check(-1, "ad", "商业广告与招揽：发送者推销或转售商品、服务、账号或资源，例如“代开”“代充”“代注册”、云服务器或国际站账号、接码、代理 IP、刷粉、软件破解，或发布价格、折扣、“招代理”“承接业务”，或引导私聊、加好友、进群或频道做生意。没有链接或联系方式也算。正常聊天中的个人推荐、对某个产品的提问不算。", 2)
	check(-2, "ad", custom, 1)
	check(-1, "unknown", oldAd, 1)
}
