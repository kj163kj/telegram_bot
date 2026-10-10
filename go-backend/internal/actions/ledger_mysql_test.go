package actions_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/actions"
	"telegram-verify/go-backend/internal/config"
	"telegram-verify/go-backend/internal/database"
	"telegram-verify/go-backend/internal/migrate"
	"telegram-verify/go-backend/internal/telegram"
)

type fixtureToken string

func (t fixtureToken) BotToken(context.Context) (string, error) { return string(t), nil }

func TestMySQLActionRecovery(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	db, err := database.Open(context.Background(), config.Load())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(context.Background(), db.DB); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var payloads []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		payloads = append(payloads, p)
		count := len(payloads)
		mu.Unlock()
		if count == 1 {
			w.WriteHeader(429)
			fmt.Fprint(w, `{"ok":false,"error_code":429,"description":"retry","parameters":{"retry_after":1}}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}))
	defer server.Close()
	ctx := actions.WithEvent(context.Background(), db, fmt.Sprintf("fixture:%d", time.Now().UnixNano()))
	tg := telegram.NewClient(server.URL, fixtureToken("fixture"), time.Second)
	original := time.Now().Add(time.Hour)
	later := original.Add(time.Hour)
	if err := tg.RestrictChatMember(ctx, -960001, 960101, map[string]any{"can_send_messages": false}, &original); err == nil {
		t.Fatal("expected 429")
	}
	for i := 0; i < 2; i++ {
		if err := tg.RestrictChatMember(ctx, -960001, 960101, map[string]any{"can_send_messages": false}, &later); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	if len(payloads) != 2 || payloads[0]["until_date"] != payloads[1]["until_date"] {
		t.Fatalf("replayed or changed action: %v", payloads)
	}
	mu.Unlock()
	var lostCalls int
	lost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if strings.HasSuffix(r.URL.Path, "banChatMember") {
			lostCalls++
		}
		mu.Unlock()
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	}))
	defer lost.Close()
	tg = telegram.NewClient(lost.URL, fixtureToken("fixture"), time.Second)
	unknownCtx := actions.WithEvent(context.Background(), db, fmt.Sprintf("unknown:%d", time.Now().UnixNano()))
	for i := 0; i < 2; i++ {
		if err := tg.BanChatMember(unknownCtx, -960001, 960101, false); !errors.Is(err, actions.ErrUnknown) {
			t.Fatalf("unknown outcome not retained: %v", err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if lostCalls != 1 {
		t.Fatalf("replayed unknown external action %d times", lostCalls)
	}
}

func TestMySQLObservedBanConfirmsUnknownAction(t *testing.T) {
	if os.Getenv("NMVERIFY_RUN_MYSQL_TESTS") != "1" {
		t.Skip("requires isolated MySQL")
	}
	db, err := database.Open(context.Background(), config.Load())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate.Run(context.Background(), db.DB); err != nil {
		t.Fatal(err)
	}
	var mutations, queries int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "getChatMember") {
			queries++
			fmt.Fprint(w, `{"ok":true,"result":{"status":"kicked","until_date":0}}`)
			return
		}
		mutations++
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	}))
	defer upstream.Close()
	ctx := actions.WithEvent(context.Background(), db, fmt.Sprintf("observed-ban:%d", time.Now().UnixNano()))
	tg := telegram.NewClient(upstream.URL, fixtureToken("fixture"), time.Second)
	for i := 0; i < 2; i++ {
		if err := tg.BanChatMember(ctx, -960051, 960052, false); err != nil {
			t.Fatal(err)
		}
	}
	if mutations != 1 || queries != 1 {
		t.Fatalf("mutations=%d queries=%d", mutations, queries)
	}
}
