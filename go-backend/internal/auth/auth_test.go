package auth

import (
	"context"
	"testing"
)

type fakeAdminLoader struct{ admin *Admin }

func (f fakeAdminLoader) AdminByID(context.Context, int64) (*Admin, error) { return f.admin, nil }

func TestJWTCompatibilityClaims(t *testing.T) {
	service := New("unit-test-secret", fakeAdminLoader{})
	token, err := service.CreateToken(Admin{ID: 7, Username: "admin", Role: "super_admin"})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := service.ParseToken(token)
	if err != nil {
		t.Fatal(err)
	}
	if claims.AdminID != 7 || claims.Subject != "admin" || claims.Role != "super_admin" {
		t.Fatalf("unexpected claims: %#v", claims)
	}
	if claims.ExpiresAt == nil || claims.IssuedAt == nil || claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time).Hours() != 24 {
		t.Fatal("JWT must remain valid for 24 hours")
	}
}

func TestPasswordHashCompatibility(t *testing.T) {
	hash, err := HashPassword("123456")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword("123456", hash) || VerifyPassword("wrong", hash) {
		t.Fatal("bcrypt password compatibility failed")
	}
}
