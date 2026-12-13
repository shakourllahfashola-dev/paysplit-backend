package security

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPasswordPolicyAndBCrypt(t *testing.T) {
	if err := ValidatePasswordPolicy("weak"); err == nil {
		t.Fatal("expected error for weak password")
	}
	if err := ValidatePasswordPolicy("alllowercase1"); err == nil {
		t.Fatal("expected error when uppercase missing")
	}
	if err := ValidatePasswordPolicy("ValidPass1"); err != nil {
		t.Fatalf("expected valid password, got %v", err)
	}

	hash, err := HashPassword("ValidPass1")
	if err != nil {
		t.Fatalf("hash error: %v", err)
	}
	if !VerifyPassword("ValidPass1", hash) {
		t.Fatal("expected password verification to succeed")
	}
	if VerifyPassword("WrongPass1", hash) {
		t.Fatal("expected password verification to fail")
	}
}

func TestJWTRoundTrip(t *testing.T) {
	mgr, err := NewJWTManager("0123456789abcdef0123456789abcdef", 15*time.Minute)
	if err != nil {
		t.Fatalf("failed to create JWTManager: %v", err)
	}

	userID := uuid.New()
	tok, err := mgr.IssueAccessToken(userID, "ada@example.com", "CUSTOMER", true, "APPROVED")
	if err != nil {
		t.Fatalf("issue token error: %v", err)
	}

	claims, err := mgr.ParseAccessToken(tok)
	if err != nil {
		t.Fatalf("parse token error: %v", err)
	}
	if claims.Subject != userID.String() || claims.Role != "CUSTOMER" || !claims.EmailVerified {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}

func TestHMACAndMasking(t *testing.T) {
	payload := []byte(`{"event":"charge.success"}`)
	secret := "sk_test_secret"
	mac := hmac.New(sha512.New, []byte(secret))
	_, _ = mac.Write(payload)
	sig := hex.EncodeToString(mac.Sum(nil))

	if !VerifyHMACSHA512(payload, sig, secret) {
		t.Fatal("expected valid HMAC-SHA512 signature")
	}
	if VerifyHMACSHA512(payload, "deadbeef", secret) {
		t.Fatal("expected invalid signature to fail")
	}
	if got := MaskIdentifier("0123456789"); got != "****6789" {
		t.Fatalf("expected ****6789, got %s", got)
	}
	if got := MaskIdentifier("1234"); got != "****" {
		t.Fatalf("expected ****, got %s", got)
	}
}

func TestOTPAndOpaqueToken(t *testing.T) {
	otp, err := GenerateNumericOTP(6)
	if err != nil || len(otp) != 6 {
		t.Fatalf("expected 6-digit OTP, got %q (err=%v)", otp, err)
	}
	tok, err := GenerateOpaqueToken(32)
	if err != nil || len(tok) < 32 {
		t.Fatalf("expected opaque token, got %q (err=%v)", tok, err)
	}
}
