package api

import (
	"strconv"
	"testing"
	"time"
)

func TestValidateAuthDate(t *testing.T) {
	now := strconv.FormatInt(time.Now().Unix(), 10)
	if err := validateAuthDate(now, time.Hour); err != nil {
		t.Fatalf("current auth_date should be accepted: %v", err)
	}
	expired := strconv.FormatInt(time.Now().Add(-2*time.Hour).Unix(), 10)
	if err := validateAuthDate(expired, time.Hour); err == nil {
		t.Fatal("expired auth_date should be rejected")
	}
	if err := validateAuthDate("invalid", time.Hour); err == nil {
		t.Fatal("invalid auth_date should be rejected")
	}
	future := strconv.FormatInt(time.Now().Add(2*time.Minute).Unix(), 10)
	if err := validateAuthDate(future, time.Hour); err == nil {
		t.Fatal("future auth_date should be rejected")
	}
}

func TestVerificationReady(t *testing.T) {
	tests := []struct {
		human, required, channel, ready bool
	}{
		{false, false, false, false},
		{true, false, false, true},
		{true, true, false, false},
		{true, true, true, true},
	}
	for _, test := range tests {
		if actual := verificationReady(test.human, test.required, test.channel); actual != test.ready {
			t.Fatalf("verificationReady(%v,%v,%v)=%v, want %v", test.human, test.required, test.channel, actual, test.ready)
		}
	}
}
