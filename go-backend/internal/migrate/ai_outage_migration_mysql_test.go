package migrate

import "testing"

// Migration 042 turns past "AI 审核暂不可用" safety reviews into AI-unavailable
// records. Only undecided ones are archived; other reviews are untouched.
func TestMySQLAIOutageMigrationRelabelsOnlyAIErrorReviews(t *testing.T) {
	ctx, conn := migrationTestConnection(t)
	if _, err := conn.ExecContext(ctx, `CREATE TEMPORARY TABLE moderation_reviews (
id BIGINT AUTO_INCREMENT PRIMARY KEY, event_key VARCHAR(128) NOT NULL, source VARCHAR(32) NOT NULL DEFAULT 'ai',
status VARCHAR(32) NOT NULL DEFAULT 'pending', resolution TEXT NULL, decision_json JSON NULL, evidence TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	fixtures := []struct {
		key, source, status, resolution, decision string
		wantSource, wantStatus                    string
		wantArchived                              bool
	}{
		{"ai-error:-1:1", "system", "pending", "", "", "ai_unavailable", "resolved", true},
		{"ai-error:-1:2", "system", "in_progress", "", "", "ai_unavailable", "resolved", true},
		{"ai-error:-1:3", "system", "in_progress", "", "{}", "ai_unavailable", "in_progress", false},
		{"ai-error:-1:4", "system", "resolved", "handled", "", "ai_unavailable", "resolved", false},
		{"rate-expired:-1:5", "system", "pending", "", "", "system", "pending", false},
		{"ai:-1:6", "ai", "pending", "", "", "ai", "pending", false},
	}
	for _, f := range fixtures {
		var resolution, decision any
		if f.resolution != "" {
			resolution = f.resolution
		}
		if f.decision != "" {
			decision = f.decision
		}
		if _, err := conn.ExecContext(ctx, "INSERT INTO moderation_reviews (event_key,source,status,resolution,decision_json,evidence) VALUES (?,?,?,?,?,'AI 审核暂不可用：AI returned 503')", f.key, f.source, f.status, resolution, decision); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyPending(ctx, conn, []migration{temporaryMigration(t, 42)}); err != nil {
		t.Fatal(err)
	}
	for _, f := range fixtures {
		var source, status string
		var resolution *string
		if err := conn.QueryRowContext(ctx, "SELECT source,status,resolution FROM moderation_reviews WHERE event_key=?", f.key).Scan(&source, &status, &resolution); err != nil {
			t.Fatal(err)
		}
		archived := resolution != nil && len(*resolution) > 0 && *resolution != f.resolution
		if source != f.wantSource || status != f.wantStatus || archived != f.wantArchived {
			t.Errorf("%s: source=%s status=%s archived=%v, want %s %s %v", f.key, source, status, archived, f.wantSource, f.wantStatus, f.wantArchived)
		}
	}
	var outages int
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM ai_review_outages").Scan(&outages); err != nil || outages != 0 {
		t.Fatalf("outage table missing or not empty: %d %v", outages, err)
	}
}
