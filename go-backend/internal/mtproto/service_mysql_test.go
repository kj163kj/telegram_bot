package mtproto

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/store"
)

func mysqlService(t *testing.T) (context.Context, *database.DB, *store.Store, *Service) {
	t.Helper()
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, config.Load())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := migrate.Run(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	service, err := New(db, "isolated-mtproto-test-secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, db, store.New(db, time.Millisecond), service
}

// setApp saves the shared Telegram app (系统配置 -> Telegram API) for one
// test and restores the stored values after it.
func setApp(t *testing.T, ctx context.Context, db *database.DB, apiID, apiHash string) {
	t.Helper()
	saved := map[string]string{}
	for key, value := range map[string]string{"telegram_api_id": apiID, "telegram_api_hash": apiHash} {
		var old string
		if err := db.QueryRowContext(ctx, "SELECT value FROM settings WHERE `key`=?", key).Scan(&old); err == nil {
			saved[key] = old
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO settings (`key`,value) VALUES (?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)", key, value); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for key, value := range saved {
			db.ExecContext(context.Background(), "UPDATE settings SET value=? WHERE `key`=?", value, key)
		}
	})
}

func TestMySQLAccountSecretsAreEncrypted(t *testing.T) {
	ctx, db, _, service := mysqlService(t)
	if _, err := db.ExecContext(ctx, "DELETE FROM mtproto_account"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.ExecContext(ctx, "DELETE FROM mtproto_account") })
	const apiHash = "0123456789abcdef0123456789abcdef"
	setApp(t, ctx, db, "12345", apiHash)
	if err := service.store.begin(ctx, 12345, "+8613800000000"); err != nil {
		t.Fatal(err)
	}
	if err := service.store.codeSent(ctx, "code-hash-value"); err != nil {
		t.Fatal(err)
	}
	storage := sessionStorage{service.store}
	if err := storage.StoreSession(ctx, []byte(`{"auth_key":"secret-session"}`)); err != nil {
		t.Fatal(err)
	}
	var rawCode, rawSession string
	var rawHash sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT api_hash,phone_code_hash,session FROM mtproto_account WHERE id=1").Scan(&rawHash, &rawCode, &rawSession); err != nil {
		t.Fatal(err)
	}
	// The api_hash lives in the shared settings only.
	if rawHash.Valid {
		t.Fatalf("api_hash copied into the account row: %q", rawHash.String)
	}
	for _, raw := range []string{rawCode, rawSession} {
		if strings.Contains(raw, apiHash) || strings.Contains(raw, "code-hash") || strings.Contains(raw, "secret-session") {
			t.Fatalf("secret stored in the clear: %s", raw)
		}
	}
	account, err := service.Account(ctx)
	if err != nil || account.APIID != 12345 || account.apiHash != apiHash || account.codeHash != "code-hash-value" || account.Status != StatusCodeSent || !account.Configured() {
		t.Fatalf("account %+v err %v", account, err)
	}
	if data, err := storage.LoadSession(ctx); err != nil || string(data) != `{"auth_key":"secret-session"}` {
		t.Fatalf("session %q err %v", data, err)
	}
	// Another JWT_SECRET cannot read the stored login.
	other, err := New(db, "a-different-secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Account(ctx); err == nil {
		t.Fatal("a different key decrypted the account")
	}
	if err := service.store.signedOut(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.LoadSession(ctx); err == nil {
		t.Fatal("session kept after logout")
	}
	if account, _ := service.Account(ctx); account.Status != StatusLoggedOut || account.apiHash != apiHash {
		t.Fatalf("logout should keep the credentials: %+v", account)
	}
}

// The cleanup account uses the Telegram app saved in 系统配置: logging in
// needs it, and without it a logged-in account is not used.
func TestMySQLAccountUsesTheSharedApp(t *testing.T) {
	ctx, db, _, service := mysqlService(t)
	if _, err := db.ExecContext(ctx, "DELETE FROM mtproto_account"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.ExecContext(ctx, "DELETE FROM mtproto_account") })
	setApp(t, ctx, db, "", "")
	if err := service.SendCode(ctx, "+8613800000000"); !errors.Is(err, ErrNoAppCredentials) {
		t.Fatalf("login without the app: %v", err)
	}
	if err := service.SendCode(ctx, "13800000000"); err == nil || errors.Is(err, ErrNoAppCredentials) {
		t.Fatalf("a bad phone number should be refused first: %v", err)
	}
	var rows int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mtproto_account").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("a refused login wrote the account: %d %v", rows, err)
	}
	account, err := service.Account(ctx)
	if err != nil || account.Configured() || account.Status != StatusLoggedOut {
		t.Fatalf("empty account %+v err %v", account, err)
	}

	setApp(t, ctx, db, "12345", "0123456789abcdef0123456789abcdef")
	if err := service.store.begin(ctx, 12345, "+8613800000000"); err != nil {
		t.Fatal(err)
	}
	if err := service.store.activate(ctx, 42, "Cleaner"); err != nil {
		t.Fatal(err)
	}
	if active, err := service.Active(ctx); err != nil || !active {
		t.Fatalf("active with the app: %v %v", active, err)
	}
	// The app removed in 系统配置: the login stays, but is not used.
	setApp(t, ctx, db, "12345", "")
	if active, err := service.Active(ctx); err != nil || active {
		t.Fatalf("active without the app: %v %v", active, err)
	}
	var unavailable ErrHistoryUnavailable
	if _, err := service.UserMessages(ctx, -1000009706009, 77, 120, 5); !errors.As(err, &unavailable) || !strings.Contains(unavailable.Reason, "Telegram API") {
		t.Fatalf("history without the app: %v", err)
	}
	if account, _ := service.Account(ctx); account.Status != StatusActive || account.Name != "Cleaner" {
		t.Fatalf("the login was dropped: %+v", account)
	}
}

func TestMySQLRunDueCleansDueGroupsOnly(t *testing.T) {
	ctx, db, data, service := mysqlService(t)
	noPause(t)
	const (
		due       = int64(-1000009701001)
		recent    = int64(-1000009701002)
		off       = int64(-1000009701003)
		notJoined = int64(-1000009701004)
		requested = int64(-1000009701005)
		basic     = int64(-9701006)
	)
	chats := []int64{due, recent, off, notJoined, requested, basic}
	clean := func() {
		for _, chatID := range chats {
			for _, query := range []string{"DELETE FROM deleted_cleanup_runs WHERE chat_id=?", "DELETE FROM deleted_account_cleanups WHERE chat_id=?", "DELETE FROM group_settings WHERE chat_id=?", "DELETE FROM `groups` WHERE chat_id=?"} {
				db.ExecContext(ctx, query, chatID)
			}
		}
		db.ExecContext(ctx, "DELETE FROM mtproto_account")
	}
	clean()
	t.Cleanup(clean)
	for _, chatID := range chats {
		if _, err := db.ExecContext(ctx, "INSERT INTO `groups` (chat_id,title,enabled) VALUES (?,'Cleanup',1)", chatID); err != nil {
			t.Fatal(err)
		}
		enabled := "1"
		if chatID == off {
			enabled = "0"
		}
		if err := data.UpdateGroupSettings(ctx, chatID, map[string]string{"deleted_cleanup_enabled": enabled, "deleted_cleanup_interval_hours": "24"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO deleted_cleanup_runs (chat_id,started_at,finished_at,status) VALUES (?,UTC_TIMESTAMP()-INTERVAL 1 HOUR,UTC_TIMESTAMP()-INTERVAL 1 HOUR,'done'),(?,UTC_TIMESTAMP()-INTERVAL 1 HOUR,UTC_TIMESTAMP()-INTERVAL 1 HOUR,'done')", recent, requested); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE deleted_cleanup_runs SET requested_at=UTC_TIMESTAMP() WHERE chat_id=?", requested); err != nil {
		t.Fatal(err)
	}

	group := &fakeGroup{}
	group.removed = []fakeMember{person(1, true), person(2, false)}
	group.members = []fakeMember{person(3, true)}
	remover := &fakeRemover{}
	connections := 0
	service.accountConn = func(ctx context.Context, account Account, fn func(context.Context, groupAPI, map[int64]int64) error) error {
		connections++
		return fn(ctx, group, map[int64]int64{9701001: 1, 9701002: 2, 9701003: 3, 9701005: 5})
	}

	// Not logged in: nothing runs.
	if err := service.RunDue(ctx, data, remover); err != nil || connections != 0 {
		t.Fatalf("ran without a login: %v %d", err, connections)
	}
	setApp(t, ctx, db, "1", "0123456789abcdef0123456789abcdef")
	if err := service.store.begin(ctx, 1, "+8613800000000"); err != nil {
		t.Fatal(err)
	}
	if err := service.store.activate(ctx, 42, "Cleaner"); err != nil {
		t.Fatal(err)
	}
	if err := service.RunDue(ctx, data, remover); err != nil || connections != 1 {
		t.Fatalf("run: %v connections %d", err, connections)
	}
	runs := map[int64]string{}
	rows, err := db.QueryContext(ctx, "SELECT chat_id,CONCAT(status,' ',unbanned,' ',kicked,' ',COALESCE(last_error,''),' ',requested_at IS NULL) FROM deleted_cleanup_runs WHERE chat_id IN (?,?,?,?,?,?)", due, recent, off, notJoined, requested, basic)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var chatID int64
		var summary string
		if err := rows.Scan(&chatID, &summary); err != nil {
			t.Fatal(err)
		}
		runs[chatID] = summary
	}
	rows.Close()
	if !strings.HasPrefix(runs[due], "done 1 1") || !strings.HasPrefix(runs[requested], "done 1 1") || !strings.HasSuffix(runs[requested], " 1") {
		t.Fatalf("due groups: %v", runs)
	}
	if runs[recent] != "done 0 0  1" {
		t.Fatalf("a group run an hour ago ran again: %q", runs[recent])
	}
	if _, ok := runs[off]; ok {
		t.Fatalf("a group with the cleanup off ran: %v", runs)
	}
	if !strings.HasPrefix(runs[notJoined], "failed 0 0 Telegram 用户账号不在这个群里") || !strings.HasPrefix(runs[basic], "failed 0 0 只有超级群") {
		t.Fatalf("groups the account cannot clean: %v", runs)
	}
	var recorded int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM deleted_account_cleanups WHERE chat_id=? AND status='done'", due).Scan(&recorded); err != nil || recorded != 2 {
		t.Fatalf("records %d err %v", recorded, err)
	}
	// The bot did the removals, in the groups that were due.
	removedIn := map[int64]int{}
	for _, call := range remover.calls {
		removedIn[call.chatID]++
	}
	if len(removedIn) != 2 || removedIn[due] != 2 || removedIn[requested] != 2 {
		t.Fatalf("removals by group: %v", removedIn)
	}

	// Nothing is due now: no connection at all.
	if err := service.RunDue(ctx, data, remover); err != nil || connections != 1 {
		t.Fatalf("second run: %v connections %d", err, connections)
	}

	// A lost login signs the account out instead of retrying forever.
	if _, err := db.ExecContext(ctx, "UPDATE deleted_cleanup_runs SET requested_at=UTC_TIMESTAMP() WHERE chat_id=?", due); err != nil {
		t.Fatal(err)
	}
	service.accountConn = func(context.Context, Account, func(context.Context, groupAPI, map[int64]int64) error) error {
		return tgerr.New(401, "AUTH_KEY_UNREGISTERED")
	}
	if err := service.RunDue(ctx, data, remover); err != nil {
		t.Fatal(err)
	}
	account, _ := service.Account(ctx)
	if account.Status != StatusLoggedOut || !strings.Contains(account.LastError, "重新登录") {
		t.Fatalf("account after a lost login: %+v", account)
	}

	// The account in use elsewhere: the run waits for the next tick.
	if err := service.store.activate(ctx, 42, "Cleaner"); err != nil {
		t.Fatal(err)
	}
	release, err := service.lock(ctx, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunDue(ctx, data, remover); err != nil {
		t.Fatalf("busy account: %v", err)
	}
	release()
	if _, err := service.SignIn(ctx, "12345"); !errors.As(err, new(LoginError)) {
		t.Fatalf("sign-in without a code request: %v", err)
	}
	_ = tg.InputChannel{}
}

func TestMySQLUserMessagesNeedsTheAccountInTheGroup(t *testing.T) {
	ctx, db, _, service := mysqlService(t)
	if _, err := db.ExecContext(ctx, "DELETE FROM mtproto_account"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.ExecContext(ctx, "DELETE FROM mtproto_account") })
	const chatID = int64(-1000009706001)
	history := newHistory(12)
	connections := 0
	service.accountConn = func(ctx context.Context, account Account, fn func(context.Context, groupAPI, map[int64]int64) error) error {
		connections++
		return fn(ctx, history, map[int64]int64{9706001: 1})
	}
	var unavailable ErrHistoryUnavailable
	if _, err := service.UserMessages(ctx, chatID, 77, 120, 5); !errors.As(err, &unavailable) || connections != 0 {
		t.Fatalf("not logged in: %v connections %d", err, connections)
	}
	if active, err := service.Active(ctx); err != nil || active {
		t.Fatalf("active before login: %v %v", active, err)
	}
	setApp(t, ctx, db, "1", "0123456789abcdef0123456789abcdef")
	if err := service.store.begin(ctx, 1, "+8613800000000"); err != nil {
		t.Fatal(err)
	}
	if err := service.store.activate(ctx, 42, "Cleaner"); err != nil {
		t.Fatal(err)
	}
	if active, err := service.Active(ctx); err != nil || !active {
		t.Fatalf("active after login: %v %v", active, err)
	}
	ids, err := service.UserMessages(ctx, chatID, 77, 120, 5)
	if err != nil || len(ids) != 5 || ids[0] != 120 {
		t.Fatalf("latest 5: %v err %v", ids, err)
	}
	if ids, err := service.UserMessages(ctx, chatID, 77, 120, 0); err != nil || len(ids) != 12 {
		t.Fatalf("all: %d err %v", len(ids), err)
	}
	if _, err := service.UserMessages(ctx, -1000009706002, 77, 120, 0); !errors.As(err, &unavailable) {
		t.Fatalf("a group the account is not in: %v", err)
	}
	// Busy with a cleanup: the lookup waits, then reports it.
	release, err := service.lock(ctx, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	_, err = service.UserMessages(waitCtx, chatID, 77, 120, 5)
	cancel()
	release()
	if err == nil {
		t.Fatal("a lookup ran while the account was in use")
	}
}
