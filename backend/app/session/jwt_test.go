package session

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func TestVerifyAcceptsSessionToken(t *testing.T) {
	token, err := Sign("1234567890", testSecret)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := Verify(token, testSecret)
	if err != nil {
		t.Fatalf("expected a valid session token, got %v", err)
	}
	if claims.DiscordID != "1234567890" {
		t.Fatalf("DiscordID = %q", claims.DiscordID)
	}
}

func TestVerifyRejectsEventLogToken(t *testing.T) {
	token, err := SignEventLog("evt", "guild", "host", testSecret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(token, testSecret); err == nil {
		t.Fatal("an event-log token must not be accepted as a session")
	}
}

func TestVerifyRejectsEmptyIdentity(t *testing.T) {
	token, err := Sign("", testSecret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(token, testSecret); err == nil {
		t.Fatal("a token without a discordId must be rejected")
	}
}

func TestVerifyRejectsOtherAlgorithmsAndWrongKey(t *testing.T) {
	claims := Claims{
		DiscordID:        "1234567890",
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	}
	hs512, err := jwt.NewWithClaims(jwt.SigningMethodHS512, claims).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(hs512, testSecret); err == nil {
		t.Fatal("only HS256 should be accepted")
	}

	valid, _ := Sign("1234567890", testSecret)
	if _, err := Verify(valid, "a-completely-different-secret-value!!"); err == nil {
		t.Fatal("a token signed with another key must be rejected")
	}
}

func TestVerifyEventLogRejectsSessionToken(t *testing.T) {
	token, _ := Sign("1234567890", testSecret)
	if _, err := VerifyEventLog(token, testSecret); err == nil {
		t.Fatal("a session token must not be accepted as an event-log token")
	}
}
