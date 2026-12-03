package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"telegram-verify/go-backend/internal/config"
	webutil "telegram-verify/go-backend/internal/web"
)

// Uploaded files are served; directory contents are never listed.
func TestUploadsDoNotListDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "appearance", "logo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "appearance", "logo", "logo-1.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	server := &Server{cfg: config.Config{UploadDir: dir}, web: &webutil.Middleware{}}
	handler := server.Handler()
	for path, want := range map[string]int{
		"/api/uploads/appearance/logo/logo-1.png": http.StatusOK,
		"/uploads/appearance/logo/logo-1.png":     http.StatusOK,
		"/api/uploads/appearance/":                http.StatusNotFound,
		"/api/uploads/appearance/logo/":           http.StatusNotFound,
		"/uploads/":                               http.StatusNotFound,
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != want {
			t.Errorf("%s: status=%d, want %d (body %q)", path, response.Code, want, response.Body.String())
		}
	}
}

func TestJWTSecretMustBeStrong(t *testing.T) {
	for secret, ok := range map[string]bool{
		"":                                 false,
		"change-me":                        false,
		"short-but-not-default-secret":     false,
		"0123456789abcdef0123456789abcdef": true,
		"a-random-production-secret-of-sixty-four-characters!!": true,
	} {
		if err := (config.Config{JWTSecret: secret}).ValidateJWTSecret(); (err == nil) != ok {
			t.Errorf("secret of length %d: err=%v, want ok=%v", len(secret), err, ok)
		}
	}
}

// Signed Telegram login data opens a back-office session for at most an hour.
func TestAdminTelegramLoginDataExpiresWithinAnHour(t *testing.T) {
	recent := strconv.FormatInt(time.Now().Add(-30*time.Minute).Unix(), 10)
	old := strconv.FormatInt(time.Now().Add(-2*time.Hour).Unix(), 10)
	if err := validateAuthDate(recent, adminTelegramLoginMaxAge); err != nil {
		t.Fatalf("30-minute-old login data rejected: %v", err)
	}
	if err := validateAuthDate(old, adminTelegramLoginMaxAge); err == nil {
		t.Fatal("2-hour-old login data still opens a session")
	}
}
