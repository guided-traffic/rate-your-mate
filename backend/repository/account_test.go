package repository

import "testing"

func TestIsAccountActive(t *testing.T) {
	forEachDB(t, func(t *testing.T) {
		repo := NewUserRepository()
		alice := mustUser(t, repo, "76561198000000001", "alice")
		bob := mustUser(t, repo, "76561198000000002", "bob")

		check := func(id uint64, steamID string, want bool) {
			t.Helper()
			got, err := repo.IsAccountActive(id, steamID)
			if err != nil || got != want {
				t.Fatalf("IsAccountActive(%d, %s) = %v, %v; want %v", id, steamID, got, err, want)
			}
		}
		check(alice.ID, alice.SteamID, true)
		check(alice.ID, bob.SteamID, false) // ID and Steam ID must belong together
		check(9999, alice.SteamID, false)

		if err := repo.BanUser(bob.SteamID, "bob", "", "admin"); err != nil {
			t.Fatal(err)
		}
		check(bob.ID, bob.SteamID, false)
		check(alice.ID, alice.SteamID, true)

		if err := repo.DeleteByID(alice.ID); err != nil {
			t.Fatal(err)
		}
		check(alice.ID, alice.SteamID, false)
	})
}
