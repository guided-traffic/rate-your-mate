package config

import (
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/joho/godotenv"
)

// Config holds all configuration for the application
type Config struct {
	// Server
	Port        string
	FrontendURL string
	BackendURL  string

	// Database
	DBType string // "sqlite", "mysql" or "postgres"
	DBPath string // SQLite database path

	// MySQL
	MySQLHost            string
	MySQLPort            int
	MySQLUser            string
	MySQLPassword        string
	MySQLDatabase        string
	MySQLTLSEnabled      bool
	MySQLTLSSkipVerify   bool
	MySQLTLSCACert       string // Path to CA certificate
	MySQLMaxOpenConns    int
	MySQLMaxIdleConns    int
	MySQLConnMaxLifetime time.Duration
	MySQLConnMaxIdleTime time.Duration

	// PostgreSQL
	PostgresHost            string
	PostgresPort            int
	PostgresUser            string
	PostgresPassword        string
	PostgresDatabase        string
	PostgresSSLMode         string // libpq sslmode: disable, allow, prefer, require, verify-ca, verify-full
	PostgresSSLRootCert     string // Path to CA certificate
	PostgresMaxOpenConns    int
	PostgresMaxIdleConns    int
	PostgresConnMaxLifetime time.Duration
	PostgresConnMaxIdleTime time.Duration

	// Steam
	SteamAPIKey string

	// JWT
	JWTSecret         string
	JWTExpirationDays int

	// Credits
	CreditIntervalMinutes int
	CreditMax             int

	// Voting
	VotingPaused           bool
	VotingPausedAt         time.Time // Timestamp when voting was paused (for freezing credit generation)
	VotingStart            time.Time // Votes are possible from here ...
	VotingEnd              time.Time // ... until just before here; both zero: no limit. Stored in the database.
	VoteVisibilityMode     string    // "user_choice", "all_secret", "all_public" - Default: user_choice
	NegativeVotingDisabled bool      // When true, negative achievements cannot be voted
	NegativeVoteMaxPoints  int       // Most points a single negative vote can give (1 to MaxVotePoints)
	NegativeVoteCost       int       // Credits per point of a negative vote; a positive point costs 1

	// Ranking
	MinVotesForRanking int // Minimum total votes before rankings are displayed

	// Admin
	AdminSteamIDs []string
	AdminPassword string // Optional password for additional admin panel security

	// BannedSteamIDs are banned by deployment configuration. Unlike bans stored in
	// the database, they apply from the first start of a fresh installation and
	// cannot be lifted from the admin panel.
	BannedSteamIDs []string

	// Games
	PinnedGameIDs    []int  // App IDs of pinned/featured games
	GameMetadataPath string // Path to game_metadata.json (can be overridden via ConfigMap)

	// Games for at least this many players are marked in the games list; 0
	// turns the level off. Primary is meant to be the size of the LAN party.
	PlayerHighlightPrimary   int
	PlayerHighlightSecondary int

	// Countdown
	CountdownTarget time.Time // Target time for countdown (when it reaches zero, voting pause is lifted)

	// mu guards the fields in RuntimeSettings. Admins and the countdown watcher
	// change them while requests read them, so after Load they are accessed
	// only through Runtime and UpdateRuntime.
	mu sync.RWMutex
}

// RuntimeSettings are the settings that change while the server runs: admins
// edit them through PUT /admin/settings and the countdown watcher lifts the
// voting pause.
type RuntimeSettings struct {
	CreditIntervalMinutes  int
	CreditMax              int
	VotingPaused           bool
	VotingPausedAt         time.Time
	VotingStart            time.Time
	VotingEnd              time.Time
	VoteVisibilityMode     string
	NegativeVotingDisabled bool
	MinVotesForRanking     int
	CountdownTarget        time.Time
}

// HasVotingWindow reports whether voting is limited to a time window.
func (r RuntimeSettings) HasVotingWindow() bool {
	return !r.VotingStart.IsZero() && !r.VotingEnd.IsZero()
}

// InVotingWindow reports whether now is inside the voting window. Without a
// window every time is.
func (r RuntimeSettings) InVotingWindow(now time.Time) bool {
	return !r.HasVotingWindow() || (!now.Before(r.VotingStart) && now.Before(r.VotingEnd))
}

// FormatVotingWindow returns both ends of the voting window as RFC3339, or
// two nils without a window.
func (r RuntimeSettings) FormatVotingWindow() (start, end *string) {
	if !r.HasVotingWindow() {
		return nil, nil
	}
	s, e := r.VotingStart.Format(time.RFC3339), r.VotingEnd.Format(time.RFC3339)
	return &s, &e
}

// Runtime returns a consistent copy of the runtime settings.
func (c *Config) Runtime() RuntimeSettings {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.runtimeLocked()
}

// UpdateRuntime applies fn to the runtime settings atomically and returns the
// result. fn must not block; side effects belong after the call.
func (c *Config) UpdateRuntime(fn func(*RuntimeSettings)) RuntimeSettings {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.runtimeLocked()
	fn(&r)
	c.CreditIntervalMinutes = r.CreditIntervalMinutes
	c.CreditMax = r.CreditMax
	c.VotingPaused = r.VotingPaused
	c.VotingPausedAt = r.VotingPausedAt
	c.VotingStart = r.VotingStart
	c.VotingEnd = r.VotingEnd
	c.VoteVisibilityMode = r.VoteVisibilityMode
	c.NegativeVotingDisabled = r.NegativeVotingDisabled
	c.MinVotesForRanking = r.MinVotesForRanking
	c.CountdownTarget = r.CountdownTarget
	return r
}

func (c *Config) runtimeLocked() RuntimeSettings {
	return RuntimeSettings{
		CreditIntervalMinutes:  c.CreditIntervalMinutes,
		CreditMax:              c.CreditMax,
		VotingPaused:           c.VotingPaused,
		VotingPausedAt:         c.VotingPausedAt,
		VotingStart:            c.VotingStart,
		VotingEnd:              c.VotingEnd,
		VoteVisibilityMode:     c.VoteVisibilityMode,
		NegativeVotingDisabled: c.NegativeVotingDisabled,
		MinVotesForRanking:     c.MinVotesForRanking,
		CountdownTarget:        c.CountdownTarget,
	}
}

// MaxVotePoints is the most points a single vote can give.
const MaxVotePoints = 3

// minCreditIntervalMinutes is the shortest credit interval; the credit
// service divides by it.
const minCreditIntervalMinutes = 1

// Load reads configuration from environment variables
func Load() *Config {
	// Load .env file if it exists (for local development)
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, using environment variables")
	}

	cfg := &Config{
		// Server
		Port:        getEnv("PORT", "8080"),
		FrontendURL: getEnv("FRONTEND_URL", "http://localhost:4200"),
		BackendURL:  getEnv("BACKEND_URL", "http://localhost:8080"),

		// Database
		DBType: getEnv("DB_TYPE", "sqlite"),
		DBPath: getEnv("DB_PATH", "data/rate-your-mate.db"),

		// MySQL
		MySQLHost:            getEnv("MYSQL_HOST", "localhost"),
		MySQLPort:            getEnvAsInt("MYSQL_PORT", 3306),
		MySQLUser:            getEnv("MYSQL_USER", ""),
		MySQLPassword:        getEnv("MYSQL_PASSWORD", ""),
		MySQLDatabase:        getEnv("MYSQL_DATABASE", "rate_your_mate"),
		MySQLTLSEnabled:      getEnvAsBool("MYSQL_TLS_ENABLED", false),
		MySQLTLSSkipVerify:   getEnvAsBool("MYSQL_TLS_SKIP_VERIFY", false),
		MySQLTLSCACert:       getEnv("MYSQL_TLS_CA_CERT", ""),
		MySQLMaxOpenConns:    getEnvAsInt("MYSQL_MAX_OPEN_CONNS", 25),
		MySQLMaxIdleConns:    getEnvAsInt("MYSQL_MAX_IDLE_CONNS", 5),
		MySQLConnMaxLifetime: getEnvAsDuration("MYSQL_CONN_MAX_LIFETIME", 5*time.Minute),
		MySQLConnMaxIdleTime: getEnvAsDuration("MYSQL_CONN_MAX_IDLE_TIME", 1*time.Minute),

		// PostgreSQL
		PostgresHost:            getEnv("POSTGRES_HOST", "localhost"),
		PostgresPort:            getEnvAsInt("POSTGRES_PORT", 5432),
		PostgresUser:            getEnv("POSTGRES_USER", ""),
		PostgresPassword:        getEnv("POSTGRES_PASSWORD", ""),
		PostgresDatabase:        getEnv("POSTGRES_DATABASE", "rate_your_mate"),
		PostgresSSLMode:         getEnv("POSTGRES_SSLMODE", "prefer"),
		PostgresSSLRootCert:     getEnv("POSTGRES_SSLROOTCERT", ""),
		PostgresMaxOpenConns:    getEnvAsInt("POSTGRES_MAX_OPEN_CONNS", 25),
		PostgresMaxIdleConns:    getEnvAsInt("POSTGRES_MAX_IDLE_CONNS", 5),
		PostgresConnMaxLifetime: getEnvAsDuration("POSTGRES_CONN_MAX_LIFETIME", 5*time.Minute),
		PostgresConnMaxIdleTime: getEnvAsDuration("POSTGRES_CONN_MAX_IDLE_TIME", 1*time.Minute),

		// Steam & Auth
		SteamAPIKey:       getEnv("STEAM_API_KEY", ""),
		JWTSecret:         getEnv("JWT_SECRET", ""),
		JWTExpirationDays: getEnvAsInt("JWT_EXPIRATION_DAYS", 7),

		// Credits
		CreditIntervalMinutes: getEnvAsInt("CREDIT_INTERVAL_MINUTES", 10),
		CreditMax:             getEnvAsInt("CREDIT_MAX", 5),

		// Voting visibility - default to user choice
		VoteVisibilityMode: getEnv("VOTE_VISIBILITY_MODE", "user_choice"),

		// Negative votes
		NegativeVoteMaxPoints: getEnvAsInt("NEGATIVE_VOTE_MAX_POINTS", 1),
		NegativeVoteCost:      getEnvAsInt("NEGATIVE_VOTE_COST", 3),

		// Ranking
		MinVotesForRanking: getEnvAsInt("MIN_VOTES_FOR_RANKING", 10),

		// Admin
		AdminSteamIDs:  getEnvAsStringSlice("ADMIN_STEAM_IDS", []string{}),
		AdminPassword:  getEnv("ADMIN_PASSWORD", ""),
		BannedSteamIDs: getEnvAsStringSlice("BANNED_STEAM_IDS", []string{}),
		PinnedGameIDs:  getEnvAsIntSlice("PINNED_GAME_IDS", []int{}),

		// Game Metadata (default path, can be overridden via ConfigMap mount in K8s)
		GameMetadataPath: getEnv("GAME_METADATA_PATH", "defaults/game_metadata.json"),

		// Marking of games by player count
		PlayerHighlightPrimary:   getEnvAsInt("PLAYER_HIGHLIGHT_PRIMARY", 0),
		PlayerHighlightSecondary: getEnvAsInt("PLAYER_HIGHLIGHT_SECONDARY", 0),

		// Countdown
		CountdownTarget: getEnvAsTime("COUNTDOWN_TARGET", time.Time{}),
	}

	// Validate required configuration
	cfg.validate()

	return cfg
}

// validate checks that all required configuration is present
func (c *Config) validate() {
	if c.SteamAPIKey == "" {
		log.Println("WARNING: STEAM_API_KEY is not set - Steam profile data will not be available")
	}
	if c.JWTSecret == "" {
		log.Fatal("FATAL: JWT_SECRET must be set")
	}
	if c.CreditIntervalMinutes < minCreditIntervalMinutes {
		log.Printf("WARNING: CREDIT_INTERVAL_MINUTES=%d is below the minimum, using %d", c.CreditIntervalMinutes, minCreditIntervalMinutes)
		c.CreditIntervalMinutes = minCreditIntervalMinutes
	}
	if clamped := min(max(c.NegativeVoteMaxPoints, 1), MaxVotePoints); clamped != c.NegativeVoteMaxPoints {
		log.Printf("WARNING: NEGATIVE_VOTE_MAX_POINTS=%d is not between 1 and %d, using %d", c.NegativeVoteMaxPoints, MaxVotePoints, clamped)
		c.NegativeVoteMaxPoints = clamped
	}
	if c.NegativeVoteCost < 1 {
		log.Printf("WARNING: NEGATIVE_VOTE_COST=%d is below the minimum, using 1", c.NegativeVoteCost)
		c.NegativeVoteCost = 1
	}
	if c.NegativeVoteCost > c.CreditMax {
		log.Printf("WARNING: NEGATIVE_VOTE_COST=%d is above CREDIT_MAX=%d, nobody can afford a negative vote", c.NegativeVoteCost, c.CreditMax)
	}
	if c.PlayerHighlightPrimary > 0 && c.PlayerHighlightSecondary >= c.PlayerHighlightPrimary {
		log.Printf("WARNING: PLAYER_HIGHLIGHT_SECONDARY=%d has no effect, it is not below PLAYER_HIGHLIGHT_PRIMARY=%d", c.PlayerHighlightSecondary, c.PlayerHighlightPrimary)
	}
	for _, id := range c.BannedSteamIDs {
		if slices.Contains(c.AdminSteamIDs, id) {
			log.Printf("WARNING: Steam ID %s is listed in both ADMIN_STEAM_IDS and BANNED_STEAM_IDS - the ban takes precedence", id)
		}
	}
	if len(c.BannedSteamIDs) > 0 {
		log.Printf("%d Steam ID(s) banned via BANNED_STEAM_IDS", len(c.BannedSteamIDs))
	}
}

// getEnv reads an environment variable or returns a default value
func getEnv(key, defaultValue string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return defaultValue
}

// getEnvAsInt reads an environment variable as integer or returns a default value
func getEnvAsInt(key string, defaultValue int) int {
	if value, exists := os.LookupEnv(key); exists {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}

// getEnvAsBool reads an environment variable as boolean or returns a default value
func getEnvAsBool(key string, defaultValue bool) bool {
	if value, exists := os.LookupEnv(key); exists {
		if boolValue, err := strconv.ParseBool(value); err == nil {
			return boolValue
		}
	}
	return defaultValue
}

// getEnvAsDuration reads an environment variable as duration or returns a default value
// Supports formats like "5m", "1h", "30s"
func getEnvAsDuration(key string, defaultValue time.Duration) time.Duration {
	if value, exists := os.LookupEnv(key); exists {
		if duration, err := time.ParseDuration(value); err == nil {
			return duration
		}
	}
	return defaultValue
}

// getEnvAsStringSlice reads an environment variable as a comma-separated list of strings
func getEnvAsStringSlice(key string, defaultValue []string) []string {
	if value, exists := os.LookupEnv(key); exists && value != "" {
		parts := strings.Split(value, ",")
		result := make([]string, 0, len(parts))
		for _, part := range parts {
			trimmed := strings.TrimSpace(part)
			if trimmed != "" {
				result = append(result, trimmed)
			}
		}
		return result
	}
	return defaultValue
}

// getEnvAsIntSlice reads an environment variable as a comma-separated list of integers
func getEnvAsIntSlice(key string, defaultValue []int) []int {
	if value, exists := os.LookupEnv(key); exists && value != "" {
		parts := strings.Split(value, ",")
		result := make([]int, 0, len(parts))
		for _, part := range parts {
			trimmed := strings.TrimSpace(part)
			if trimmed != "" {
				if intValue, err := strconv.Atoi(trimmed); err == nil {
					result = append(result, intValue)
				}
			}
		}
		return result
	}
	return defaultValue
}

// getEnvAsTime reads an environment variable as a time.Time (RFC3339 format) or returns a default value
// Supports formats like "2024-12-31T18:00:00Z" or "2024-12-31T19:00:00+01:00"
func getEnvAsTime(key string, defaultValue time.Time) time.Time {
	if value, exists := os.LookupEnv(key); exists && value != "" {
		if t, err := time.Parse(time.RFC3339, value); err == nil {
			return t
		}
		log.Printf("WARNING: Failed to parse %s as RFC3339 time: %s", key, value)
	}
	return defaultValue
}

// IsAdmin checks if the given Steam ID is in the admin list.
// A Steam ID that is also banned via configuration is never an admin.
func (c *Config) IsAdmin(steamID string) bool {
	if c.IsBannedByConfig(steamID) {
		return false
	}
	return slices.Contains(c.AdminSteamIDs, steamID)
}

// IsBannedByConfig checks if the given Steam ID is in the configured ban list
// (BANNED_STEAM_IDS).
func (c *Config) IsBannedByConfig(steamID string) bool {
	return slices.Contains(c.BannedSteamIDs, steamID)
}
