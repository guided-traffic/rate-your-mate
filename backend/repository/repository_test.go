package repository

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/database"
	"github.com/guided-traffic/rate-your-mate/backend/models"
)

// The repository tests run against every database the environment provides:
//
//   - SQLite always (a fresh file in a temp dir).
//   - PostgreSQL when RYM_TEST_POSTGRES_HOST is set, plus RYM_TEST_POSTGRES_PORT,
//     RYM_TEST_POSTGRES_USER and RYM_TEST_POSTGRES_PASSWORD.
//   - MySQL/MariaDB when RYM_TEST_MYSQL_HOST is set, plus RYM_TEST_MYSQL_PORT,
//     RYM_TEST_MYSQL_USER and RYM_TEST_MYSQL_PASSWORD.
//
// PostgreSQL and MySQL get a new, randomly named database per test, created by
// the application's own startup path; the user needs the privilege to create
// databases.

// TestMain pins the process time zone to UTC, as in the container image.
// SQLite stores CURRENT_TIMESTAMP as UTC text and compares it as text with the
// timestamps Go binds in time.Local; on a host with a non-UTC zone fresh rows
// look stale. That is existing SQLite behaviour, not under test here.
func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

type dbCase struct {
	name string
	cfg  func(t *testing.T) database.Config
}

func dbCases() []dbCase {
	cases := []dbCase{{
		name: "sqlite",
		cfg: func(t *testing.T) database.Config {
			return database.Config{
				Type:       database.DBTypeSQLite,
				SQLitePath: filepath.Join(t.TempDir(), "test.db"),
			}
		},
	}}

	if host := os.Getenv("RYM_TEST_POSTGRES_HOST"); host != "" {
		cases = append(cases, dbCase{
			name: "postgres",
			cfg: func(t *testing.T) database.Config {
				return database.Config{
					Type: database.DBTypePostgres,
					Postgres: database.PostgresConfig{
						Host:            host,
						Port:            envInt("RYM_TEST_POSTGRES_PORT", 5432),
						User:            os.Getenv("RYM_TEST_POSTGRES_USER"),
						Password:        os.Getenv("RYM_TEST_POSTGRES_PASSWORD"),
						Database:        randomDBName(t),
						SSLMode:         "disable",
						MaxOpenConns:    5,
						MaxIdleConns:    2,
						ConnMaxLifetime: time.Minute,
						ConnMaxIdleTime: time.Minute,
					},
				}
			},
		})
	}

	if host := os.Getenv("RYM_TEST_MYSQL_HOST"); host != "" {
		cases = append(cases, dbCase{
			name: "mysql",
			cfg: func(t *testing.T) database.Config {
				return database.Config{
					Type: database.DBTypeMySQL,
					MySQL: database.MySQLConfig{
						Host:            host,
						Port:            envInt("RYM_TEST_MYSQL_PORT", 3306),
						User:            os.Getenv("RYM_TEST_MYSQL_USER"),
						Password:        os.Getenv("RYM_TEST_MYSQL_PASSWORD"),
						Database:        randomDBName(t),
						MaxOpenConns:    5,
						MaxIdleConns:    2,
						ConnMaxLifetime: time.Minute,
						ConnMaxIdleTime: time.Minute,
					},
				}
			},
		})
	}

	return cases
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return v
	}
	return def
}

func randomDBName(t *testing.T) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "rym_test_" + hex.EncodeToString(b)
}

// forEachDB runs fn once per available database, each time on a freshly
// migrated, empty schema.
func forEachDB(t *testing.T, fn func(t *testing.T)) {
	t.Helper()
	for _, c := range dbCases() {
		t.Run(c.name, func(t *testing.T) {
			if err := database.Init(c.cfg(t)); err != nil {
				t.Fatalf("database.Init: %v", err)
			}
			t.Cleanup(func() { database.Close() })
			fn(t)
		})
	}
}

func mustUser(t *testing.T, repo *UserRepository, steamID, name string) *models.User {
	t.Helper()
	u, isNew, err := repo.FindOrCreate(steamID, name, "https://a/"+name, "https://s/"+name, "https://p/"+name)
	if err != nil {
		t.Fatalf("FindOrCreate(%s): %v", steamID, err)
	}
	if !isNew || u.ID == 0 {
		t.Fatalf("FindOrCreate(%s): isNew=%v id=%d, want new user with id", steamID, isNew, u.ID)
	}
	return u
}

func mustVote(t *testing.T, repo *VoteRepository, from, to uint64, achievement string, secret bool) *models.Vote {
	t.Helper()
	v := &models.Vote{FromUserID: from, ToUserID: to, AchievementID: achievement, Points: 1, IsSecret: secret}
	if err := repo.Create(v); err != nil {
		t.Fatalf("vote Create: %v", err)
	}
	if v.ID == 0 {
		t.Fatal("vote Create: id not set")
	}
	return v
}

func TestUserRepository(t *testing.T) {
	forEachDB(t, func(t *testing.T) {
		users := NewUserRepository()

		alice := mustUser(t, users, "76561198000000001", "alice")
		bob := mustUser(t, users, "76561198000000002", "bob")
		if alice.ID == bob.ID {
			t.Fatal("two users got the same id")
		}

		// Existing user: profile update, not a new row.
		again, isNew, err := users.FindOrCreate(alice.SteamID, "alice2", "a2", "s2", "p2")
		if err != nil || isNew || again.ID != alice.ID {
			t.Fatalf("FindOrCreate existing: user=%+v isNew=%v err=%v", again, isNew, err)
		}
		got, err := users.GetByID(alice.ID)
		if err != nil || got == nil || got.Username != "alice2" || got.AvatarURL != "a2" {
			t.Fatalf("GetByID after update: %+v, %v", got, err)
		}
		if got.LastGamesRefreshAt != nil {
			t.Fatalf("LastGamesRefreshAt = %v, want nil", got.LastGamesRefreshAt)
		}

		if u, err := users.GetBySteamID(bob.SteamID); err != nil || u == nil || u.ID != bob.ID {
			t.Fatalf("GetBySteamID: %+v, %v", u, err)
		}
		if u, err := users.GetBySteamID("missing"); err != nil || u != nil {
			t.Fatalf("GetBySteamID(missing): %+v, %v", u, err)
		}
		if u, err := users.GetByID(999999); err != nil || u != nil {
			t.Fatalf("GetByID(missing): %+v, %v", u, err)
		}

		all, err := users.GetAll()
		if err != nil || len(all) != 2 || all[0].Username != "alice2" {
			t.Fatalf("GetAll: %+v, %v", all, err)
		}
		admin, err := users.GetAllForAdmin()
		if err != nil || len(admin) != 2 {
			t.Fatalf("GetAllForAdmin: %+v, %v", admin, err)
		}

		// Credits
		creditAt := time.Now().Add(-time.Hour).Truncate(time.Second)
		if err := users.UpdateCredits(alice.ID, 3, creditAt); err != nil {
			t.Fatalf("UpdateCredits: %v", err)
		}
		got, _ = users.GetByID(alice.ID)
		if got.Credits != 3 || got.LastCreditAt.Sub(creditAt).Abs() > time.Second {
			t.Fatalf("after UpdateCredits: credits=%d lastCreditAt=%v want 3 %v", got.Credits, got.LastCreditAt, creditAt)
		}
		if err := users.DeductCredits(alice.ID, 2); err != nil {
			t.Fatalf("DeductCredits: %v", err)
		}
		if err := users.DeductCredits(alice.ID, 2); err == nil {
			t.Fatal("DeductCredits beyond balance: want error")
		}
		if err := users.DeductCredit(alice.ID); err != nil {
			t.Fatalf("DeductCredit: %v", err)
		}

		// alice 0, bob 0 -> both get one; with max 1 a second round changes nothing.
		if n, err := users.GiveEveryoneCredit(1); err != nil || n != 2 {
			t.Fatalf("GiveEveryoneCredit: n=%d err=%v, want 2", n, err)
		}
		if n, err := users.GiveEveryoneCredit(1); err != nil || n != 0 {
			t.Fatalf("GiveEveryoneCredit at max: n=%d err=%v, want 0", n, err)
		}
		got, _ = users.GetByID(bob.ID)
		if got.Credits != 1 {
			t.Fatalf("bob credits = %d, want 1", got.Credits)
		}
		if n, err := users.ResetAllCredits(); err != nil || n != 2 {
			t.Fatalf("ResetAllCredits: n=%d err=%v", n, err)
		}
		got, _ = users.GetByID(bob.ID)
		if got.Credits != 0 {
			t.Fatalf("bob credits after reset = %d", got.Credits)
		}

		if err := users.UpdateLastGamesRefresh(bob.ID); err != nil {
			t.Fatalf("UpdateLastGamesRefresh: %v", err)
		}
		got, _ = users.GetByID(bob.ID)
		if got.LastGamesRefreshAt == nil || time.Since(*got.LastGamesRefreshAt).Abs() > time.Minute {
			t.Fatalf("LastGamesRefreshAt = %v, want about now", got.LastGamesRefreshAt)
		}

		// ShiftAllLastCreditAt never moves a timestamp into the future.
		if err := users.UpdateCredits(alice.ID, 0, creditAt); err != nil {
			t.Fatal(err)
		}
		if err := users.ShiftAllLastCreditAt(30 * time.Minute); err != nil {
			t.Fatalf("ShiftAllLastCreditAt: %v", err)
		}
		got, _ = users.GetByID(alice.ID)
		if want := creditAt.Add(30 * time.Minute); got.LastCreditAt.Sub(want).Abs() > time.Second {
			t.Fatalf("shifted LastCreditAt = %v, want %v", got.LastCreditAt, want)
		}

		// Bans
		if banned, err := users.IsBanned(bob.SteamID); err != nil || banned {
			t.Fatalf("IsBanned before ban: %v %v", banned, err)
		}
		if err := users.BanUser(bob.SteamID, "bob", "toxic", alice.SteamID); err != nil {
			t.Fatalf("BanUser: %v", err)
		}
		if banned, err := users.IsBanned(bob.SteamID); err != nil || !banned {
			t.Fatalf("IsBanned after ban: %v %v", banned, err)
		}
		ban, err := users.GetBannedUser(bob.SteamID)
		if err != nil || ban == nil || ban.Reason != "toxic" || ban.BannedBy != alice.SteamID || ban.BannedAt.IsZero() {
			t.Fatalf("GetBannedUser: %+v, %v", ban, err)
		}
		if ban, err := users.GetBannedUser("missing"); err != nil || ban != nil {
			t.Fatalf("GetBannedUser(missing): %+v, %v", ban, err)
		}
		if list, err := users.GetAllBannedUsers(); err != nil || len(list) != 1 {
			t.Fatalf("GetAllBannedUsers: %+v, %v", list, err)
		}
		if err := users.UnbanUser(bob.SteamID); err != nil {
			t.Fatalf("UnbanUser: %v", err)
		}
		if banned, _ := users.IsBanned(bob.SteamID); banned {
			t.Fatal("still banned after UnbanUser")
		}

		if err := users.DeleteBySteamID(bob.SteamID); err != nil {
			t.Fatalf("DeleteBySteamID: %v", err)
		}
		if err := users.DeleteByID(alice.ID); err != nil {
			t.Fatalf("DeleteByID: %v", err)
		}
		if all, _ := users.GetAll(); len(all) != 0 {
			t.Fatalf("users left after delete: %+v", all)
		}
	})
}

func TestVoteRepository(t *testing.T) {
	forEachDB(t, func(t *testing.T) {
		users := NewUserRepository()
		votes := NewVoteRepository()

		a := mustUser(t, users, "76561198000000011", "anna")
		b := mustUser(t, users, "76561198000000012", "ben")
		c := mustUser(t, users, "76561198000000013", "carl")

		comment := "nice clutch"
		v1 := &models.Vote{FromUserID: a.ID, ToUserID: b.ID, AchievementID: "pro-player", Points: 1, Comment: &comment}
		if err := votes.Create(v1); err != nil || v1.ID == 0 {
			t.Fatalf("Create: id=%d err=%v", v1.ID, err)
		}
		mustVote(t, votes, c.ID, b.ID, "pro-player", false)
		mustVote(t, votes, a.ID, c.ID, "pro-player", false)
		vSecret := mustVote(t, votes, a.ID, c.ID, "toxic", true)
		vInvalid := mustVote(t, votes, b.ID, a.ID, "pro-player", false)

		// Self votes are rejected by the schema.
		if err := votes.Create(&models.Vote{FromUserID: a.ID, ToUserID: a.ID, AchievementID: "pro-player", Points: 1}); err == nil {
			t.Fatal("self vote: want constraint error")
		}

		got, err := votes.GetByID(v1.ID)
		if err != nil || got == nil {
			t.Fatalf("GetByID: %+v, %v", got, err)
		}
		if got.FromUser.ID != a.ID || got.ToUser.ID != b.ID || got.Comment == nil || *got.Comment != comment ||
			got.IsSecret || got.IsInvalidated || got.Achievement.ID != "pro-player" || got.CreatedAt.IsZero() {
			t.Fatalf("GetByID content: %+v", got)
		}
		if got, err := votes.GetByID(999999); err != nil || got != nil {
			t.Fatalf("GetByID(missing): %+v, %v", got, err)
		}

		recent, err := votes.GetRecent(3)
		if err != nil || len(recent) != 3 {
			t.Fatalf("GetRecent(3): %d, %v", len(recent), err)
		}
		forB, err := votes.GetVotesForUser(b.ID)
		if err != nil || len(forB) != 2 {
			t.Fatalf("GetVotesForUser: %d, %v", len(forB), err)
		}
		if secret, err := votes.GetByID(vSecret.ID); err != nil || secret == nil || !secret.IsSecret {
			t.Fatalf("secret vote: %+v, %v", secret, err)
		}

		// Invalidation toggles and is excluded from counts.
		state, err := votes.ToggleInvalidation(vInvalid.ID)
		if err != nil || !state {
			t.Fatalf("ToggleInvalidation on: %v %v", state, err)
		}
		if n, err := votes.GetTotalVoteCount(); err != nil || n != 4 {
			t.Fatalf("GetTotalVoteCount: %d %v, want 4", n, err)
		}
		if state, err := votes.ToggleInvalidation(vInvalid.ID); err != nil || state {
			t.Fatalf("ToggleInvalidation off: %v %v", state, err)
		}
		if _, err := votes.ToggleInvalidation(vInvalid.ID); err != nil {
			t.Fatal(err)
		}

		lb, err := votes.GetLeaderboard(3)
		if err != nil {
			t.Fatalf("GetLeaderboard: %v", err)
		}
		var pro *AchievementLeaderboard
		for i := range lb {
			if lb[i].Achievement.ID == "pro-player" {
				pro = &lb[i]
			}
		}
		if pro == nil || len(pro.Leaders) != 2 || pro.Leaders[0].User.ID != b.ID || pro.Leaders[0].VoteCount != 2 {
			t.Fatalf("pro-player leaderboard: %+v", pro)
		}

		// ben: +2 net, 1st pro-player (+5) = 7; carl: +1 -1 = 0, 2nd (+3) = 3;
		// anna: only an invalidated vote = 0.
		ranking, err := votes.GetGlobalRanking()
		if err != nil || len(ranking) != 3 {
			t.Fatalf("GetGlobalRanking: %+v, %v", ranking, err)
		}
		if ranking[0].User.ID != b.ID || ranking[0].TotalScore != 7 || ranking[0].BonusPoints != 5 || ranking[0].Rank != 1 {
			t.Fatalf("ranking[0] = %+v", ranking[0])
		}
		if ranking[1].User.ID != c.ID || ranking[1].NetVotes != 0 || ranking[1].TotalScore != 3 {
			t.Fatalf("ranking[1] = %+v", ranking[1])
		}

		champs, err := votes.GetChampions()
		if err != nil || champs.King == nil || champs.King.User.ID != b.ID || champs.Third == nil {
			t.Fatalf("GetChampions: %+v, %v", champs, err)
		}
		if r, err := votes.GetUserRank(c.ID); err != nil || r == nil || r.Rank != 2 {
			t.Fatalf("GetUserRank: %+v, %v", r, err)
		}

		// Banned users drop out of the ranking.
		if err := users.BanUser(b.SteamID, b.Username, "", a.SteamID); err != nil {
			t.Fatal(err)
		}
		if ranking, _ := votes.GetGlobalRanking(); len(ranking) != 2 {
			t.Fatalf("ranking with banned user: %d entries, want 2", len(ranking))
		}

		// Deleting a user removes their votes (ON DELETE CASCADE).
		if err := users.DeleteByID(c.ID); err != nil {
			t.Fatal(err)
		}
		if n, _ := votes.GetTotalVoteCount(); n != 1 { // anna->ben stays; ben->anna is invalidated
			t.Fatalf("valid votes after deleting carl: %d, want 1", n)
		}

		if n, err := votes.DeleteAll(); err != nil || n != 2 {
			t.Fatalf("DeleteAll: %d %v", n, err)
		}
	})
}

func TestChatRepository(t *testing.T) {
	forEachDB(t, func(t *testing.T) {
		users := NewUserRepository()
		votes := NewVoteRepository()
		chat := NewChatRepository()

		a := mustUser(t, users, "76561198000000021", "dora")
		b := mustUser(t, users, "76561198000000022", "emil")
		mustVote(t, votes, b.ID, a.ID, "pro-player", false)
		mustVote(t, votes, b.ID, a.ID, "pro-player", false)
		mustVote(t, votes, b.ID, a.ID, "toxic", false)

		badges, err := chat.GetUserAchievementBadges(a.ID)
		if err != nil || len(badges) != 2 || badges[0].ID != "pro-player" || badges[0].Count != 2 {
			t.Fatalf("GetUserAchievementBadges: %+v, %v", badges, err)
		}

		msg := &models.ChatMessage{UserID: a.ID, Message: "gg?", Achievements: `[{"id":"pro-player","count":2}]`}
		if err := chat.Create(msg); err != nil || msg.ID == 0 {
			t.Fatalf("Create: id=%d err=%v", msg.ID, err)
		}
		if err := chat.Create(&models.ChatMessage{UserID: b.ID, Message: "second", Achievements: "[]"}); err != nil {
			t.Fatal(err)
		}

		got, err := chat.GetByID(msg.ID)
		if err != nil || got.Message != "gg?" || got.User.ID != a.ID || len(got.Achievements) != 1 || got.CreatedAt.IsZero() {
			t.Fatalf("GetByID: %+v, %v", got, err)
		}
		recent, err := chat.GetRecent(10)
		if err != nil || len(recent) != 2 {
			t.Fatalf("GetRecent: %+v, %v", recent, err)
		}
	})
}

func TestGameCacheRepository(t *testing.T) {
	forEachDB(t, func(t *testing.T) {
		cache := NewGameCacheRepository()

		if err := cache.InsertIfNotExists(730, "Counter-Strike 2"); err != nil {
			t.Fatalf("InsertIfNotExists: %v", err)
		}
		if err := cache.InsertIfNotExists(730, "duplicate ignored"); err != nil {
			t.Fatalf("InsertIfNotExists duplicate: %v", err)
		}
		g, err := cache.GetByAppID(730)
		if err != nil || g == nil || g.Name != "Counter-Strike 2" || g.ReviewScore != -1 || g.FetchedAt.Year() != 1970 {
			t.Fatalf("GetByAppID after insert: %+v, %v", g, err)
		}
		if g, err := cache.GetByAppID(1); err != nil || g != nil {
			t.Fatalf("GetByAppID(missing): %+v, %v", g, err)
		}

		// A never-fetched game needs a sync.
		if n, err := cache.CountGamesNeedingSync(24*time.Hour, time.Hour); err != nil || n != 1 {
			t.Fatalf("CountGamesNeedingSync: %d %v, want 1", n, err)
		}

		price := &GamePriceInfo{IsFree: true, PriceCents: 0, OriginalCents: 1999, DiscountPercent: 100, PriceFormatted: "Free", ReviewScore: 88}
		if err := cache.Upsert(730, "CS2", []string{"Multi-player", "PvP"}, price); err != nil {
			t.Fatalf("Upsert: %v", err)
		}
		g, _ = cache.GetByAppID(730)
		if g.Name != "CS2" || !g.IsFree || g.OriginalCents != 1999 || g.ReviewScore != 88 || g.FetchFailed ||
			len(g.GetCategories()) != 2 || time.Since(g.FetchedAt).Abs() > time.Minute {
			t.Fatalf("after Upsert: %+v", g)
		}

		if err := cache.UpsertWithStatus(252490, "Rust", nil, nil, true); err != nil {
			t.Fatalf("UpsertWithStatus: %v", err)
		}
		g, _ = cache.GetByAppID(252490)
		if !g.FetchFailed || g.ReviewScore != -1 {
			t.Fatalf("failed fetch: %+v", g)
		}

		all, err := cache.GetAll()
		if err != nil || len(all) != 2 || all[0].Name != "CS2" {
			t.Fatalf("GetAll: %+v, %v", all, err)
		}

		// Fresh entries are not stale; the failed one is due once retryDelay has passed.
		if stale, err := cache.GetStaleGames(time.Hour); err != nil || len(stale) != 0 {
			t.Fatalf("GetStaleGames: %+v, %v", stale, err)
		}
		if due, err := cache.GetGamesNeedingSync(time.Hour, -time.Minute); err != nil || len(due) != 1 || due[0].AppID != 252490 {
			t.Fatalf("GetGamesNeedingSync: %+v, %v", due, err)
		}

		if err := cache.InvalidateAll(); err != nil {
			t.Fatalf("InvalidateAll: %v", err)
		}
		if n, _ := cache.CountGamesNeedingSync(time.Hour, time.Hour); n != 2 {
			t.Fatalf("after InvalidateAll: %d need sync, want 2", n)
		}
		if stale, _ := cache.GetStaleGames(time.Hour); len(stale) != 2 {
			t.Fatalf("after InvalidateAll: %d stale, want 2", len(stale))
		}

		if err := cache.Delete(730); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if err := cache.DeleteAll(); err != nil {
			t.Fatalf("DeleteAll: %v", err)
		}
		if all, _ := cache.GetAll(); len(all) != 0 {
			t.Fatalf("left after DeleteAll: %+v", all)
		}
	})
}

func TestGameOwnerRepository(t *testing.T) {
	forEachDB(t, func(t *testing.T) {
		owners := NewGameOwnerRepository()

		if err := owners.Upsert(730, "76561198000000031", 10); err != nil {
			t.Fatalf("Upsert: %v", err)
		}
		if err := owners.Upsert(730, "76561198000000031", 50); err != nil {
			t.Fatalf("Upsert again: %v", err)
		}
		games := []struct {
			AppID           int
			PlaytimeForever int
		}{{730, 100}, {252490, 5}, {4000, 0}}
		if err := owners.UpsertBatch("76561198000000032", games); err != nil {
			t.Fatalf("UpsertBatch: %v", err)
		}
		if err := owners.UpsertBatch("76561198000000032", games[:1]); err != nil {
			t.Fatalf("UpsertBatch again: %v", err)
		}

		list, err := owners.GetOwnersByAppID(730)
		if err != nil || len(list) != 2 || list[0].PlaytimeForever != 100 || list[1].PlaytimeForever != 50 {
			t.Fatalf("GetOwnersByAppID: %+v, %v", list, err)
		}
		ids, err := owners.GetSteamIDsByAppID(730)
		if err != nil || len(ids) != 2 || ids[0] != "76561198000000032" {
			t.Fatalf("GetSteamIDsByAppID: %v, %v", ids, err)
		}
		if n, err := owners.GetOwnerCountByAppID(730); err != nil || n != 2 {
			t.Fatalf("GetOwnerCountByAppID: %d %v", n, err)
		}
		if g, err := owners.GetGamesByUserSteamID("76561198000000032"); err != nil || len(g) != 3 {
			t.Fatalf("GetGamesByUserSteamID: %+v, %v", g, err)
		}
		grouped, err := owners.GetAllOwnersGroupedByAppID()
		if err != nil || len(grouped) != 3 || len(grouped[730]) != 2 {
			t.Fatalf("GetAllOwnersGroupedByAppID: %+v, %v", grouped, err)
		}
		if ok, err := owners.Exists(4000, "76561198000000032"); err != nil || !ok {
			t.Fatalf("Exists: %v %v", ok, err)
		}
		if ok, _ := owners.Exists(4000, "76561198000000031"); ok {
			t.Fatal("Exists for non-owner")
		}

		if err := owners.DeleteByAppID(4000); err != nil {
			t.Fatalf("DeleteByAppID: %v", err)
		}
		if err := owners.DeleteByUserSteamID("76561198000000031"); err != nil {
			t.Fatalf("DeleteByUserSteamID: %v", err)
		}
		if n, _ := owners.GetOwnerCountByAppID(730); n != 1 {
			t.Fatalf("owners of 730 after deletes: %d, want 1", n)
		}
		if err := owners.DeleteAll(); err != nil {
			t.Fatalf("DeleteAll: %v", err)
		}
		if grouped, _ := owners.GetAllOwnersGroupedByAppID(); len(grouped) != 0 {
			t.Fatalf("left after DeleteAll: %+v", grouped)
		}
	})
}

func TestHighlightedGameRepository(t *testing.T) {
	forEachDB(t, func(t *testing.T) {
		repo := NewHighlightedGameRepository()
		want := func(step string, ids ...int) {
			t.Helper()
			got, err := repo.GetAll()
			if err != nil || got == nil || !slices.Equal(got, ids) {
				t.Fatalf("%s: GetAll = %#v, %v; want %v", step, got, err, ids)
			}
		}
		set := func(appID int, on bool) {
			t.Helper()
			if err := repo.Set(appID, on); err != nil {
				t.Fatalf("Set(%d, %v): %v", appID, on, err)
			}
		}

		want("empty")
		set(5538620, true)
		set(730, true)
		set(730, true) // repeating is not an error
		want("two games", 730, 5538620)
		set(730, false)
		set(730, false)
		want("one removed", 5538620)
	})
}

func TestSettingsRepositoryVotingWindow(t *testing.T) {
	forEachDB(t, func(t *testing.T) {
		repo := NewSettingsRepository()
		want := func(step string, start, end time.Time) {
			t.Helper()
			gotStart, gotEnd, err := repo.GetVotingWindow()
			if err != nil || !gotStart.Equal(start) || !gotEnd.Equal(end) {
				t.Fatalf("%s: window = %v to %v, %v; want %v to %v", step, gotStart, gotEnd, err, start, end)
			}
		}
		set := func(start, end time.Time) {
			t.Helper()
			if err := repo.SetVotingWindow(start, end); err != nil {
				t.Fatalf("SetVotingWindow(%v, %v): %v", start, end, err)
			}
		}

		want("empty", time.Time{}, time.Time{})

		// The offset must not get lost on the way through the database.
		cet := time.FixedZone("CET", 3600)
		start, end := time.Date(2026, 12, 28, 9, 0, 0, 0, cet), time.Date(2026, 12, 29, 2, 0, 0, 0, cet)
		set(start, end)
		want("stored", start, end)
		set(start, end.Add(time.Hour))
		want("replaced", start, end.Add(time.Hour))
		set(time.Time{}, time.Time{})
		want("removed", time.Time{}, time.Time{})
		set(time.Time{}, time.Time{})

		if _, err := database.DB.Exec(`INSERT INTO app_settings (name, value) VALUES (?, ?)`, settingVotingWindow, "tomorrow"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := repo.GetVotingWindow(); err == nil {
			t.Fatal("invalid stored window accepted")
		}
	})
}

func TestSettingsRepositoryPauseAndVisibility(t *testing.T) {
	forEachDB(t, func(t *testing.T) {
		repo := NewSettingsRepository()
		want := func(step string, pausedAt time.Time, mode string) {
			t.Helper()
			gotPausedAt, err := repo.GetVotingPausedAt()
			if err != nil || !gotPausedAt.Equal(pausedAt) {
				t.Fatalf("%s: paused at %v, %v; want %v", step, gotPausedAt, err, pausedAt)
			}
			if gotMode, err := repo.GetVoteVisibilityMode(); err != nil || gotMode != mode {
				t.Fatalf("%s: mode %q, %v; want %q", step, gotMode, err, mode)
			}
		}
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}

		want("empty", time.Time{}, "")
		pausedAt := time.Date(2026, 12, 28, 23, 18, 32, 0, time.FixedZone("CET", 3600))
		must(repo.SetVotingPausedAt(pausedAt))
		want("paused", pausedAt, "")
		must(repo.SetVoteVisibilityMode("all_secret"))
		must(repo.SetVoteVisibilityMode("all_public"))
		want("both", pausedAt, "all_public")
		must(repo.SetVotingPausedAt(time.Time{}))
		want("resumed", time.Time{}, "all_public")
	})
}
