package config

import "testing"

func TestBannedSteamIDsFromEnv(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-secret")
	t.Setenv("BANNED_STEAM_IDS", " 76561198012177644 , 76561198000000002,")
	t.Setenv("ADMIN_STEAM_IDS", "76561198000000002,76561198000000003")

	cfg := Load()

	if got := len(cfg.BannedSteamIDs); got != 2 {
		t.Fatalf("len(BannedSteamIDs) = %d, want 2 (%v)", got, cfg.BannedSteamIDs)
	}
	if !cfg.IsBannedByConfig("76561198012177644") {
		t.Error("76561198012177644 should be banned")
	}
	if cfg.IsBannedByConfig("76561198000000003") {
		t.Error("76561198000000003 should not be banned")
	}
	// Ban takes precedence over admin.
	if cfg.IsAdmin("76561198000000002") {
		t.Error("an ID that is both admin and banned must not be admin")
	}
	if !cfg.IsAdmin("76561198000000003") {
		t.Error("76561198000000003 should be admin")
	}
}

func TestBannedSteamIDsDefaultEmpty(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-secret")
	t.Setenv("BANNED_STEAM_IDS", "")

	cfg := Load()

	if len(cfg.BannedSteamIDs) != 0 {
		t.Fatalf("BannedSteamIDs = %v, want empty", cfg.BannedSteamIDs)
	}
	if cfg.IsBannedByConfig("76561198012177644") {
		t.Error("nothing should be banned by default")
	}
}

// A credit interval below one minute would divide by zero in the credit
// service; it is raised to the minimum.
func TestCreditIntervalMinimum(t *testing.T) {
	for _, v := range []string{"0", "-5"} {
		t.Setenv("JWT_SECRET", "test-secret")
		t.Setenv("CREDIT_INTERVAL_MINUTES", v)
		if got := Load().CreditIntervalMinutes; got != 1 {
			t.Fatalf("CREDIT_INTERVAL_MINUTES=%s: got %d, want 1", v, got)
		}
	}
	t.Setenv("CREDIT_INTERVAL_MINUTES", "15")
	if got := Load().CreditIntervalMinutes; got != 15 {
		t.Fatalf("valid interval changed to %d", got)
	}
}

func TestPlayerHighlightFromEnv(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-secret")
	for _, tc := range []struct {
		primary, secondary         string
		wantPrimary, wantSecondary int
	}{
		{"8", "4", 8, 4},
		{"0", "4", 0, 4},
		{"", "", 0, 0},
		{"eight", "4", 0, 4},
	} {
		t.Setenv("PLAYER_HIGHLIGHT_PRIMARY", tc.primary)
		t.Setenv("PLAYER_HIGHLIGHT_SECONDARY", tc.secondary)
		cfg := Load()
		if cfg.PlayerHighlightPrimary != tc.wantPrimary || cfg.PlayerHighlightSecondary != tc.wantSecondary {
			t.Errorf("%q/%q: got %d/%d, want %d/%d", tc.primary, tc.secondary,
				cfg.PlayerHighlightPrimary, cfg.PlayerHighlightSecondary, tc.wantPrimary, tc.wantSecondary)
		}
	}
}
