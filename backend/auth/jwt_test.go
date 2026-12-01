package auth

import (
	"errors"
	"testing"
)

const bannedID = "76561198012177644"

func isBannedFixture(steamID string) bool { return steamID == bannedID }

func TestGenerateTokenRefusesBannedSteamID(t *testing.T) {
	svc := NewJWTService("test-secret", 7, isBannedFixture)

	if _, err := svc.GenerateToken(bannedID, 1, "banned"); !errors.Is(err, ErrBanned) {
		t.Fatalf("GenerateToken for banned ID: got err %v, want ErrBanned", err)
	}
	if _, err := svc.GenerateToken("76561198000000001", 2, "ok"); err != nil {
		t.Fatalf("GenerateToken for allowed ID: %v", err)
	}
}

func TestValidateTokenRejectsTokenIssuedBeforeBan(t *testing.T) {
	// A token issued while the ID was not yet banned (same secret, e.g. before a
	// redeploy with BANNED_STEAM_IDS) must be rejected once the ban is active.
	before := NewJWTService("test-secret", 7, nil)
	token, err := before.GenerateToken(bannedID, 1, "banned")
	if err != nil {
		t.Fatalf("GenerateToken without ban: %v", err)
	}

	after := NewJWTService("test-secret", 7, isBannedFixture)
	if _, err := after.ValidateToken(token); !errors.Is(err, ErrBanned) {
		t.Fatalf("ValidateToken for banned ID: got err %v, want ErrBanned", err)
	}
}

func TestValidateTokenAcceptsAllowedSteamID(t *testing.T) {
	svc := NewJWTService("test-secret", 7, isBannedFixture)
	token, err := svc.GenerateToken("76561198000000001", 2, "ok")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	claims, err := svc.ValidateToken(token)
	if err != nil {
		t.Fatalf("ValidateToken: %v", err)
	}
	if claims.SteamID != "76561198000000001" {
		t.Fatalf("claims.SteamID = %q", claims.SteamID)
	}
}
