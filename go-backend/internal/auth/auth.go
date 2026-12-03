package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

var ErrInvalidCredentials = errors.New("invalid credentials")

type Admin struct {
	ID                  int64  `json:"id"`
	Username            string `json:"username"`
	Role                string `json:"role"`
	TelegramUserID      *int64 `json:"telegram_user_id"`
	DisplayName         string `json:"display_name"`
	Active              bool   `json:"active"`
	FirstLoginCompleted bool   `json:"first_login_completed"`
	PasswordHash        string `json:"-"`
	AuthorizationSource string `json:"-"`
}

type Claims struct {
	AdminID int64  `json:"admin_id"`
	Role    string `json:"role"`
	jwt.RegisteredClaims
}

type AdminLoader interface {
	AdminByID(context.Context, int64) (*Admin, error)
}

type SessionStore interface {
	CreateSession(context.Context, string, int64, string, time.Time, time.Time) error
	SessionValid(context.Context, string, int64, string) (bool, error)
	RevokeSession(context.Context, string) error
}

type Service struct {
	secret []byte
	admins AdminLoader
}

type contextKey struct{}
type claimsKey struct{}

func New(secret string, admins AdminLoader) *Service {
	return &Service{secret: []byte(secret), admins: admins}
}

func HashPassword(password string) (string, error) {
	value, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(value), err
}

// UnusablePasswordHash hashes a random secret that is never stored or shown,
// for accounts that sign in without a password of their own.
func UnusablePasswordHash() (string, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return HashPassword(hex.EncodeToString(buffer))
}

func VerifyPassword(password, encoded string) bool {
	return bcrypt.CompareHashAndPassword([]byte(encoded), []byte(password)) == nil
}

func (s *Service) CreateToken(admin Admin) (string, error) {
	now := time.Now().UTC()
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	sessionID := hex.EncodeToString(buffer)
	claims := Claims{
		AdminID: admin.ID,
		Role:    roleOrDefault(admin.Role),
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        sessionID,
			Subject:   admin.Username,
			ExpiresAt: jwt.NewNumericDate(now.Add(24 * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(now),
		},
	}
	if sessions, ok := s.admins.(SessionStore); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := sessions.CreateSession(ctx, sessionID, admin.ID, PasswordFingerprint(admin.PasswordHash), now, now.Add(24*time.Hour)); err != nil {
			return "", err
		}
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
}

func (s *Service) ParseToken(value string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(value, &Claims{}, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, ErrInvalidCredentials
		}
		return s.secret, nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !token.Valid {
		return nil, ErrInvalidCredentials
	}
	claims, ok := token.Claims.(*Claims)
	if !ok || (claims.AdminID == 0 && claims.Subject == "") {
		return nil, ErrInvalidCredentials
	}
	return claims, nil
}

func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		if !strings.HasPrefix(strings.ToLower(header), "bearer ") {
			writeUnauthorized(w)
			return
		}
		claims, err := s.ParseToken(strings.TrimSpace(header[7:]))
		if err != nil {
			writeUnauthorized(w)
			return
		}
		admin, err := s.admins.AdminByID(r.Context(), claims.AdminID)
		if err != nil || admin == nil || !admin.Active {
			writeUnauthorized(w)
			return
		}
		if sessions, ok := s.admins.(SessionStore); ok {
			valid, err := sessions.SessionValid(r.Context(), claims.ID, admin.ID, PasswordFingerprint(admin.PasswordHash))
			if err != nil || !valid {
				writeUnauthorized(w)
				return
			}
		}
		ctx := context.WithValue(r.Context(), contextKey{}, *admin)
		ctx = context.WithValue(ctx, claimsKey{}, *claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func PasswordFingerprint(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }
func SessionID(ctx context.Context) string {
	claims, _ := ctx.Value(claimsKey{}).(Claims)
	return claims.ID
}
func Recent(ctx context.Context) bool {
	claims, ok := ctx.Value(claimsKey{}).(Claims)
	return ok && claims.IssuedAt != nil && time.Since(claims.IssuedAt.Time) < 5*time.Minute
}

func AdminFromContext(ctx context.Context) (Admin, bool) {
	admin, ok := ctx.Value(contextKey{}).(Admin)
	return admin, ok
}

func PublicAdmin(admin Admin) map[string]any {
	return map[string]any{
		"id":                    admin.ID,
		"username":              admin.Username,
		"role":                  roleOrDefault(admin.Role),
		"telegram_user_id":      admin.TelegramUserID,
		"display_name":          admin.DisplayName,
		"active":                boolInt(admin.Active),
		"first_login_completed": boolInt(admin.FirstLoginCompleted),
	}
}

func roleOrDefault(role string) string {
	if role == "" {
		return "group_admin"
	}
	return role
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"detail":"Invalid credentials"}`))
}
