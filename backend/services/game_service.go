package services

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
)

const (
	steamAPIBaseURL   = "https://api.steampowered.com"
	steamStoreBaseURL = "https://store.steampowered.com/api"
	steamCDNBaseURL   = "https://steamcdn-a.akamaihd.net/steam/apps"

	// Cache settings
	gameCacheMaxAge       = 24 * time.Hour  // Refresh game data after 24 hours
	failedFetchRetryDelay = 24 * time.Hour  // Wait 24 hours before retrying failed fetches (e.g., removed games)
	rateLimitPausePeriod  = 5 * time.Minute // Pause for 5 minutes after 429 error
)

// SyncProgressCallback is called to report sync progress
type SyncProgressCallback func(phase string, currentGame string, processed, total int)

// GameService handles game-related operations
type GameService struct {
	cfg                 *config.Config
	userRepo            *repository.UserRepository
	gameCacheRepo       *repository.GameCacheRepository
	gameOwnerRepo       *repository.GameOwnerRepository
	imageCacheService   *ImageCacheService
	gameMetadataService *GameMetadataService
	httpClient          *http.Client
	storeAPIURL         string // Steam Store API base, overridable in tests
	storeBrowseURL      string // IStoreBrowseService/GetItems endpoint, overridable in tests
	cache               *gamesCache
	rateLimiter         *rateLimiter
	syncProgress        *syncProgress
}

// syncProgress tracks background sync status
type syncProgress struct {
	mu        sync.RWMutex
	isSyncing bool
	phase     string
	current   string
	processed int
	total     int
}

// gamesCache caches the full response to avoid rebuilding it constantly
type gamesCache struct {
	buildMu   sync.Mutex // held while the response is built, so that it is built once
	mu        sync.RWMutex
	games     *models.GamesResponse
	expiresAt time.Time
}

// get returns the cached response, or nil if there is none or it has expired.
func (c *gamesCache) get() *models.GamesResponse {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.games == nil || !time.Now().Before(c.expiresAt) {
		return nil
	}
	return c.games
}

// rateLimiter tracks rate limit status
type rateLimiter struct {
	mu          sync.RWMutex
	pausedUntil time.Time
	isPaused    bool
}

// NewGameService creates a new game service
func NewGameService(cfg *config.Config, userRepo *repository.UserRepository, gameCacheRepo *repository.GameCacheRepository, gameOwnerRepo *repository.GameOwnerRepository, imageCacheService *ImageCacheService, gameMetadataService *GameMetadataService) *GameService {
	return &GameService{
		cfg:                 cfg,
		userRepo:            userRepo,
		gameCacheRepo:       gameCacheRepo,
		gameOwnerRepo:       gameOwnerRepo,
		imageCacheService:   imageCacheService,
		gameMetadataService: gameMetadataService,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
			// Steam redirects retired endpoints to its HTML front page;
			// following that would turn the failure into a JSON syntax error.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		storeAPIURL:    steamStoreBaseURL,
		storeBrowseURL: steamAPIBaseURL + "/IStoreBrowseService/GetItems/v1/",
		cache:          &gamesCache{},
		rateLimiter:    &rateLimiter{},
		syncProgress:   &syncProgress{},
	}
}

// GetMultiplayerGames returns all multiplayer games owned by registered players
func (s *GameService) GetMultiplayerGames() (*models.GamesResponse, error) {
	// Check in-memory cache first (5 minute TTL for response assembly)
	s.cache.mu.RLock()
	if s.cache.games != nil && time.Now().Before(s.cache.expiresAt) {
		cached := s.cache.games
		s.cache.mu.RUnlock()
		return cached, nil
	}
	s.cache.mu.RUnlock()

	// Fetch fresh data
	games, err := s.fetchMultiplayerGames()
	if err != nil {
		return nil, err
	}

	// Update in-memory cache
	s.cache.mu.Lock()
	s.cache.games = games
	s.cache.expiresAt = time.Now().Add(5 * time.Minute)
	s.cache.mu.Unlock()

	return games, nil
}

// InvalidateCache clears the in-memory games cache (DB cache remains)
func (s *GameService) InvalidateCache() {
	s.cache.mu.Lock()
	s.cache.games = nil
	s.cache.expiresAt = time.Time{}
	s.cache.mu.Unlock()
}

// isRateLimited checks if we're currently rate limited
func (s *GameService) isRateLimited() bool {
	s.rateLimiter.mu.RLock()
	defer s.rateLimiter.mu.RUnlock()
	return s.rateLimiter.isPaused && time.Now().Before(s.rateLimiter.pausedUntil)
}

// setRateLimited sets the rate limit pause
func (s *GameService) setRateLimited() {
	s.rateLimiter.mu.Lock()
	defer s.rateLimiter.mu.Unlock()
	s.rateLimiter.isPaused = true
	s.rateLimiter.pausedUntil = time.Now().Add(rateLimitPausePeriod)
	log.Printf("Steam API rate limited - pausing requests for %v", rateLimitPausePeriod)
}

// fetchMultiplayerGames fetches all games from all users and filters for multiplayer
func (s *GameService) fetchMultiplayerGames() (*models.GamesResponse, error) {
	// Get all registered users
	users, err := s.userRepo.GetAll()
	if err != nil {
		return nil, fmt.Errorf("failed to get users: %w", err)
	}

	if len(users) == 0 {
		return &models.GamesResponse{
			PinnedGames: []models.Game{},
			AllGames:    []models.Game{},
		}, nil
	}

	// Collect all games from all users
	gameMap := make(map[int]*models.Game) // appID -> game
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, user := range users {
		wg.Add(1)
		go func(steamID string) {
			defer wg.Done()

			games, err := s.fetchUserGames(steamID)
			if err != nil {
				log.Printf("Failed to fetch games for user %s: %v", steamID, err)
				return
			}

			mu.Lock()
			for _, g := range games {
				if existing, ok := gameMap[g.AppID]; ok {
					// Game already exists, add this owner
					existing.OwnerCount++
					existing.Owners = append(existing.Owners, steamID)
					// Keep the higher playtime
					if g.PlaytimeForever > existing.PlaytimeForever {
						existing.PlaytimeForever = g.PlaytimeForever
					}
				} else {
					// New game - try to load from DB cache first
					game := &models.Game{
						AppID:           g.AppID,
						Name:            g.Name,
						HeaderImageURL:  s.imageCacheService.GetLocalImageURL(g.AppID),
						CapsuleImageURL: fmt.Sprintf("%s/%d/capsule_231x87.jpg", steamCDNBaseURL, g.AppID),
						PlaytimeForever: g.PlaytimeForever,
						OwnerCount:      1,
						Owners:          []string{steamID},
						Categories:      []string{},
					}

					// Note: Image caching is deferred until after multiplayer filtering

					// Try to load categories and price from DB cache
					cached, err := s.gameCacheRepo.GetByAppID(g.AppID)
					if err == nil && cached != nil && !cached.IsStale(gameCacheMaxAge) {
						game.Categories = cached.GetCategories()
						if cached.Name != "" {
							game.Name = cached.Name
						}
						game.IsFree = cached.IsFree
						game.PriceCents = cached.PriceCents
						game.OriginalCents = cached.OriginalCents
						game.DiscountPercent = cached.DiscountPercent
						game.PriceFormatted = cached.PriceFormatted
						game.ReviewScore = cached.ReviewScore
					}

					gameMap[g.AppID] = game
				}
			}
			mu.Unlock()
		}(user.SteamID)
	}

	wg.Wait()

	// Identify games that need their categories fetched from Steam Store API
	var gamesToFetch []*models.Game
	for _, game := range gameMap {
		if len(game.Categories) == 0 {
			// Check DB cache again (might have been populated by another goroutine)
			cached, err := s.gameCacheRepo.GetByAppID(game.AppID)
			if err == nil && cached != nil && !cached.IsStale(gameCacheMaxAge) {
				// Check if this was a failed fetch that we should skip
				if cached.FetchFailed {
					// Skip games that failed to fetch and are still within retry delay
					if !cached.IsStale(failedFetchRetryDelay) {
						log.Printf("Skipping unavailable game %s (%d) - will retry after %v", game.Name, game.AppID, failedFetchRetryDelay)
						continue
					}
					// Retry delay expired, try fetching again
					gamesToFetch = append(gamesToFetch, game)
				} else {
					game.Categories = cached.GetCategories()
					if cached.Name != "" {
						game.Name = cached.Name
					}
					game.IsFree = cached.IsFree
					game.PriceCents = cached.PriceCents
					game.OriginalCents = cached.OriginalCents
					game.DiscountPercent = cached.DiscountPercent
					game.PriceFormatted = cached.PriceFormatted
					game.ReviewScore = cached.ReviewScore
				}
			} else {
				gamesToFetch = append(gamesToFetch, game)
			}
		}
	}

	// Sort by owner count to prioritize popular games
	sort.Slice(gamesToFetch, func(i, j int) bool {
		return gamesToFetch[i].OwnerCount > gamesToFetch[j].OwnerCount
	})

	// Fetch categories from Steam Store API (with rate limiting and DB caching)
	s.fetchGameCategories(gamesToFetch)

	// Filter for multiplayer games and build response
	var allGames []models.Game
	pinnedGameIDs := s.cfg.PinnedGameIDs

	for _, game := range gameMap {
		if game.HasMultiplayerCategory() {
			// Only cache images for multiplayer games (after filtering)
			s.imageCacheService.CacheImageAsync(game.AppID)

			// Check if pinned
			for _, pinnedID := range pinnedGameIDs {
				if pinnedID == game.AppID {
					game.IsPinned = true
					break
				}
			}
			allGames = append(allGames, *game)
		}
	}

	// Sort all games by owner count (most owners first), then by name
	sort.Slice(allGames, func(i, j int) bool {
		if allGames[i].OwnerCount != allGames[j].OwnerCount {
			return allGames[i].OwnerCount > allGames[j].OwnerCount
		}
		return allGames[i].Name < allGames[j].Name
	})

	// Separate pinned games
	var pinnedGames []models.Game
	var unpinnedGames []models.Game

	for _, game := range allGames {
		if game.IsPinned {
			pinnedGames = append(pinnedGames, game)
		} else {
			unpinnedGames = append(unpinnedGames, game)
		}
	}

	// Also add pinned games that might not be in any user's library
	for _, pinnedID := range pinnedGameIDs {
		found := false
		for _, g := range pinnedGames {
			if g.AppID == pinnedID {
				found = true
				break
			}
		}
		if !found {
			// Fetch this pinned game's details
			game, err := s.fetchGameDetails(pinnedID)
			if err != nil {
				log.Printf("Failed to fetch pinned game %d: %v", pinnedID, err)
				continue
			}
			if game != nil {
				game.IsPinned = true
				pinnedGames = append(pinnedGames, *game)
			}
		}
	}

	// Sort pinned games by their order in the config (not alphabetically)
	sort.Slice(pinnedGames, func(i, j int) bool {
		// Find index of each game in pinnedGameIDs
		indexI := -1
		indexJ := -1
		for idx, id := range pinnedGameIDs {
			if id == pinnedGames[i].AppID {
				indexI = idx
			}
			if id == pinnedGames[j].AppID {
				indexJ = idx
			}
		}
		return indexI < indexJ
	})

	// Enrich games with custom metadata (e.g., max_players)
	s.enrichGamesWithMetadata(pinnedGames)
	s.enrichGamesWithMetadata(unpinnedGames)

	return &models.GamesResponse{
		PinnedGames: pinnedGames,
		AllGames:    unpinnedGames,
	}, nil
}

// enrichGamesWithMetadata adds custom metadata to games
func (s *GameService) enrichGamesWithMetadata(games []models.Game) {
	if s.gameMetadataService == nil {
		return
	}
	for i := range games {
		if maxPlayers := s.gameMetadataService.GetMaxPlayers(games[i].AppID); maxPlayers > 0 {
			games[i].MaxPlayers = maxPlayers
		}
	}
}

// ownedGamesResponse represents Steam API response for owned games
type ownedGamesResponse struct {
	Response struct {
		GameCount int `json:"game_count"`
		Games     []struct {
			AppID           int    `json:"appid"`
			Name            string `json:"name"`
			PlaytimeForever int    `json:"playtime_forever"`
			ImgIconURL      string `json:"img_icon_url"`
		} `json:"games"`
	} `json:"response"`
}

// fetchUserGames fetches all games owned by a user
func (s *GameService) fetchUserGames(steamID string) ([]models.GameOwnership, error) {
	// Skip fake users (used for development/testing)
	if strings.HasPrefix(steamID, "FAKE_") {
		return []models.GameOwnership{}, nil
	}

	if s.cfg.SteamAPIKey == "" {
		return nil, fmt.Errorf("Steam API key not configured")
	}

	reqURL := fmt.Sprintf(
		"%s/IPlayerService/GetOwnedGames/v1/?key=%s&steamid=%s&include_appinfo=true&include_played_free_games=true",
		steamAPIBaseURL,
		s.cfg.SteamAPIKey,
		steamID,
	)

	log.Printf("[STEAM API] GET /IPlayerService/GetOwnedGames/v1 - Fetching games for user: %s", steamID)
	start := time.Now()
	resp, err := s.httpClient.Get(reqURL)
	duration := time.Since(start)
	if err != nil {
		log.Printf("[STEAM API] ERROR - GetOwnedGames failed for user %s after %v: %v", steamID, duration, err)
		return nil, fmt.Errorf("failed to call Steam API: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("[STEAM API] ERROR - GetOwnedGames returned status %d for user %s after %v", resp.StatusCode, steamID, duration)
		return nil, fmt.Errorf("Steam API returned status %d", resp.StatusCode)
	}

	var apiResp ownedGamesResponse
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		log.Printf("[STEAM API] ERROR - Failed to parse GetOwnedGames response for user %s: %v", steamID, err)
		return nil, fmt.Errorf("failed to parse Steam API response: %w", err)
	}

	log.Printf("[STEAM API] OK - GetOwnedGames returned %d games for user %s in %v", len(apiResp.Response.Games), steamID, duration)

	var games []models.GameOwnership
	var gamesToSave []struct {
		AppID           int
		PlaytimeForever int
	}

	for _, g := range apiResp.Response.Games {
		games = append(games, models.GameOwnership{
			SteamID:         steamID,
			AppID:           g.AppID,
			Name:            g.Name,
			PlaytimeForever: g.PlaytimeForever,
			IconURL:         g.ImgIconURL,
		})
		gamesToSave = append(gamesToSave, struct {
			AppID           int
			PlaytimeForever int
		}{AppID: g.AppID, PlaytimeForever: g.PlaytimeForever})
	}

	// Persist ownership data to database
	if len(gamesToSave) > 0 {
		if err := s.gameOwnerRepo.UpsertBatch(steamID, gamesToSave); err != nil {
			log.Printf("Warning: Failed to persist game ownership for user %s: %v", steamID, err)
			// Don't fail the whole operation, just log the warning
		}
	}

	return games, nil
}

// RefreshUserGames fetches and updates the games for a specific user from Steam API
// Returns error if the user is on cooldown (can only refresh every 5 minutes)
func (s *GameService) RefreshUserGames(steamID string) (int, error) {
	log.Printf("[GameRefresh] Refreshing games for user %s", steamID)

	// Fetch games from Steam API
	games, err := s.fetchUserGames(steamID)
	if err != nil {
		return 0, fmt.Errorf("failed to fetch games from Steam: %w", err)
	}

	log.Printf("[GameRefresh] User %s has %d games", steamID, len(games))

	// Invalidate in-memory cache so next request gets fresh data
	s.InvalidateCache()

	return len(games), nil
}

// storeAppDetailsResponse represents Steam Store API response
type storeAppDetailsResponse map[string]struct {
	Success bool `json:"success"`
	Data    struct {
		Name        string `json:"name"`
		HeaderImage string `json:"header_image"`
		IsFree      bool   `json:"is_free"`
		Categories  []struct {
			ID          int    `json:"id"`
			Description string `json:"description"`
		} `json:"categories"`
		PriceOverview *struct {
			Currency         string `json:"currency"`
			Initial          int    `json:"initial"`
			Final            int    `json:"final"`
			DiscountPercent  int    `json:"discount_percent"`
			InitialFormatted string `json:"initial_formatted"`
			FinalFormatted   string `json:"final_formatted"`
		} `json:"price_overview"`
	} `json:"data"`
}

// fetchGameCategories fetches categories for multiple games from Steam Store API
// Uses DB caching and respects rate limits
func (s *GameService) fetchGameCategories(games []*models.Game) {
	if len(games) == 0 {
		return
	}

	// Check if we're rate limited
	if s.isRateLimited() {
		log.Printf("Skipping Steam Store API calls - rate limited until %v", s.rateLimiter.pausedUntil)
		return
	}

	// Process sequentially with delays to avoid rate limits
	const delayBetweenRequests = 300 * time.Millisecond

	for _, game := range games {
		// Check rate limit before each request
		if s.isRateLimited() {
			log.Printf("Rate limit hit - stopping category fetches")
			return
		}

		storeData, err := s.fetchGameCategoriesFromStore(game.AppID)
		if err != nil {
			log.Printf("Could not fetch data for %s (%d): %v", game.Name, game.AppID, err)

			// Check if this is a "game not found" error (not a rate limit or network error)
			// Cache the failure so we don't retry for 24 hours
			if strings.Contains(err.Error(), "game not found") || strings.Contains(err.Error(), "not accessible") {
				log.Printf("Game %s (%d) appears to be unavailable (removed from Steam Store?) - caching failure for %v", game.Name, game.AppID, failedFetchRetryDelay)
				if cacheErr := s.gameCacheRepo.UpsertWithStatus(game.AppID, game.Name, []string{}, nil, true); cacheErr != nil {
					log.Printf("Failed to cache failed fetch for game %d: %v", game.AppID, cacheErr)
				}
			}
			continue
		}

		game.Categories = storeData.Categories
		if storeData.Name != "" {
			game.Name = storeData.Name
		}
		game.IsFree = storeData.IsFree
		game.PriceCents = storeData.PriceCents
		game.OriginalCents = storeData.OriginalCents
		game.DiscountPercent = storeData.DiscountPercent
		game.PriceFormatted = storeData.PriceFormatted
		game.ReviewScore = storeData.ReviewScore

		// Cache image using the header_image URL from Steam API
		if storeData.HeaderImageURL != "" {
			s.imageCacheService.CacheImageFromURLAsync(game.AppID, storeData.HeaderImageURL)
		}

		// Save to DB cache
		priceInfo := &repository.GamePriceInfo{
			IsFree:          storeData.IsFree,
			PriceCents:      storeData.PriceCents,
			OriginalCents:   storeData.OriginalCents,
			DiscountPercent: storeData.DiscountPercent,
			PriceFormatted:  storeData.PriceFormatted,
			ReviewScore:     storeData.ReviewScore,
		}
		if err := s.gameCacheRepo.Upsert(game.AppID, game.Name, storeData.Categories, priceInfo); err != nil {
			log.Printf("Failed to cache game %d: %v", game.AppID, err)
		}

		time.Sleep(delayBetweenRequests)
	}
}

// fetchGameCategoriesFromStore fetches categories and price for a single game from Steam Store
// Returns GameStoreData and error. Handles 429 rate limiting.
func (s *GameService) fetchGameCategoriesFromStore(appID int) (*GameStoreData, error) {
	reqURL := fmt.Sprintf("%s/appdetails?appids=%d&cc=de", s.storeAPIURL, appID)

	log.Printf("[STEAM STORE API] GET /appdetails - Fetching details for game %d", appID)
	start := time.Now()
	resp, err := s.httpClient.Get(reqURL)
	duration := time.Since(start)
	if err != nil {
		log.Printf("[STEAM STORE API] ERROR - appdetails failed for game %d after %v: %v", appID, duration, err)
		return nil, fmt.Errorf("failed to call Steam Store API: %w", err)
	}
	defer resp.Body.Close()

	// Handle rate limiting
	if resp.StatusCode == http.StatusTooManyRequests {
		log.Printf("[STEAM STORE API] WARN - Rate limited (429) for game %d after %v", appID, duration)
		s.setRateLimited()
		return nil, fmt.Errorf("rate limited (429)")
	}

	if resp.StatusCode != http.StatusOK {
		log.Printf("[STEAM STORE API] ERROR - appdetails returned status %d for game %d after %v", resp.StatusCode, appID, duration)
		return nil, fmt.Errorf("Steam Store API returned status %d", resp.StatusCode)
	}

	var apiResp storeAppDetailsResponse
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		log.Printf("[STEAM STORE API] ERROR - Failed to parse appdetails response for game %d: %v", appID, err)
		return nil, fmt.Errorf("failed to parse Steam Store API response: %w", err)
	}

	appIDStr := fmt.Sprintf("%d", appID)
	appData, ok := apiResp[appIDStr]
	if !ok || !appData.Success {
		log.Printf("[STEAM STORE API] WARN - Game %d not found or not accessible after %v", appID, duration)
		return nil, fmt.Errorf("game not found or not accessible")
	}

	log.Printf("[STEAM STORE API] OK - appdetails returned data for game %d (%s) in %v", appID, appData.Data.Name, duration)

	var categories []string
	for _, cat := range appData.Data.Categories {
		categories = append(categories, cat.Description)
	}

	// Build price info
	data := &GameStoreData{
		Name:           appData.Data.Name,
		HeaderImageURL: appData.Data.HeaderImage,
		Categories:     categories,
		IsFree:         appData.Data.IsFree,
	}

	if appData.Data.IsFree {
		data.PriceFormatted = "Free"
	} else if appData.Data.PriceOverview != nil {
		data.PriceCents = appData.Data.PriceOverview.Final
		data.OriginalCents = appData.Data.PriceOverview.Initial
		data.DiscountPercent = appData.Data.PriceOverview.DiscountPercent
		data.PriceFormatted = appData.Data.PriceOverview.FinalFormatted
	}

	// Fetch review score; on failure keep the score already cached
	score, err := s.fetchGameReviewScore(appID)
	if err != nil {
		score = s.reviewScoreFallback(appID)
		log.Printf("[STEAM WEB API] WARN - keeping cached review score %d for game %d: %v", score, appID, err)
	}
	data.ReviewScore = score

	return data, nil
}

// GameStoreData contains all data fetched from Steam Store API
type GameStoreData struct {
	Name            string
	HeaderImageURL  string
	Categories      []string
	IsFree          bool
	PriceCents      int
	OriginalCents   int
	DiscountPercent int
	PriceFormatted  string
	ReviewScore     int // Percentage of positive reviews (0-100), -1 if not enough reviews
}

// minReviewsForScore is the number of reviews below which no percentage is
// shown; a handful of reviews says little about a game.
const minReviewsForScore = 10

// steamStoreBrowseResponse is the part of the IStoreBrowseService/GetItems
// answer that carries the review summary.
type steamStoreBrowseResponse struct {
	Response struct {
		StoreItems []struct {
			AppID   int `json:"appid"`
			Success int `json:"success"`
			Reviews *struct {
				SummaryFiltered *struct {
					ReviewCount     int `json:"review_count"`
					PercentPositive int `json:"percent_positive"`
				} `json:"summary_filtered"`
			} `json:"reviews"`
		} `json:"store_items"`
	} `json:"response"`
}

// fetchGameReviewScore fetches the review score from the Steam Web API
// (IStoreBrowseService/GetItems). The store's /appreviews endpoint used before
// redirects every request to the store front page since late 2026.
//
// It returns the percentage of positive reviews (0-100), or -1 if the game has
// too few reviews. An error means the score is unknown, not that it is -1.
func (s *GameService) fetchGameReviewScore(appID int) (int, error) {
	inputJSON := fmt.Sprintf(`{"ids":[{"appid":%d}],"context":{"language":"english","country_code":"DE"},"data_request":{"include_reviews":true}}`, appID)
	reqURL := s.storeBrowseURL + "?input_json=" + url.QueryEscape(inputJSON)

	log.Printf("[STEAM WEB API] GET /IStoreBrowseService/GetItems - Fetching reviews for game %d", appID)
	start := time.Now()
	resp, err := s.httpClient.Get(reqURL)
	duration := time.Since(start)
	if err != nil {
		log.Printf("[STEAM WEB API] ERROR - GetItems failed for game %d after %v: %v", appID, duration, err)
		return 0, fmt.Errorf("failed to call GetItems: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		log.Printf("[STEAM WEB API] WARN - Rate limited (429) on GetItems for game %d after %v", appID, duration)
		s.setRateLimited()
		return 0, fmt.Errorf("rate limited (429)")
	}

	var browseResp steamStoreBrowseResponse
	if err := decodeSteamJSON(resp, &browseResp); err != nil {
		log.Printf("[STEAM WEB API] ERROR - GetItems for game %d after %v: %v", appID, duration, err)
		return 0, err
	}

	for _, item := range browseResp.Response.StoreItems {
		if item.AppID != appID {
			continue
		}
		if item.Success != 1 {
			log.Printf("[STEAM WEB API] WARN - GetItems returned success=%d for game %d after %v", item.Success, appID, duration)
			return 0, fmt.Errorf("GetItems returned success=%d", item.Success)
		}
		if item.Reviews == nil || item.Reviews.SummaryFiltered == nil || item.Reviews.SummaryFiltered.ReviewCount < minReviewsForScore {
			log.Printf("[STEAM WEB API] OK - game %d has fewer than %d reviews in %v", appID, minReviewsForScore, duration)
			return -1, nil
		}
		summary := item.Reviews.SummaryFiltered
		log.Printf("[STEAM WEB API] OK - game %d: %d%% positive (%d reviews) in %v", appID, summary.PercentPositive, summary.ReviewCount, duration)
		return summary.PercentPositive, nil
	}

	log.Printf("[STEAM WEB API] WARN - GetItems returned no item for game %d after %v", appID, duration)
	return 0, fmt.Errorf("GetItems returned no item for app %d", appID)
}

// reviewScoreFallback returns the review score already cached for a game, so
// that a failed review fetch does not overwrite a known score with -1.
func (s *GameService) reviewScoreFallback(appID int) int {
	if s.gameCacheRepo == nil {
		return -1
	}
	cached, err := s.gameCacheRepo.GetByAppID(appID)
	if err != nil || cached == nil {
		return -1
	}
	return cached.ReviewScore
}

// decodeSteamJSON decodes a Steam API answer, rejecting anything that is not a
// 200 JSON response. Redirects are not followed (see NewGameService), so a
// Steam redirect to an HTML page surfaces here as a 3xx status instead of a
// JSON syntax error.
func decodeSteamJSON(resp *http.Response, v any) error {
	if resp.StatusCode != http.StatusOK {
		if loc := resp.Header.Get("Location"); loc != "" {
			return fmt.Errorf("unexpected status %d (redirect to %s)", resp.StatusCode, loc)
		}
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "json") {
		return fmt.Errorf("unexpected content type %q", ct)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}
	return nil
}

// fetchGameDetails fetches full details for a single game (used for pinned games not in library)
// First checks DB cache, then fetches from Steam Store API if needed
func (s *GameService) fetchGameDetails(appID int) (*models.Game, error) {
	// First try DB cache
	cached, err := s.gameCacheRepo.GetByAppID(appID)
	if err == nil && cached != nil && !cached.IsStale(gameCacheMaxAge) {
		// Check if this was a failed fetch - skip unavailable games
		if cached.FetchFailed {
			if !cached.IsStale(failedFetchRetryDelay) {
				log.Printf("Skipping unavailable pinned game (%d) - will retry after %v", appID, failedFetchRetryDelay)
				return nil, fmt.Errorf("game unavailable (cached failure)")
			}
			// Retry delay expired, continue to fetch again below
		} else {
			// For cached games, try to cache image asynchronously using old CDN URL as fallback
			s.imageCacheService.CacheImageAsync(appID)
			return &models.Game{
				AppID:           appID,
				Name:            cached.Name,
				HeaderImageURL:  s.imageCacheService.GetLocalImageURL(appID),
				CapsuleImageURL: fmt.Sprintf("%s/%d/capsule_231x87.jpg", steamCDNBaseURL, appID),
				Categories:      cached.GetCategories(),
				OwnerCount:      0,
				Owners:          []string{},
				IsFree:          cached.IsFree,
				PriceCents:      cached.PriceCents,
				OriginalCents:   cached.OriginalCents,
				DiscountPercent: cached.DiscountPercent,
				PriceFormatted:  cached.PriceFormatted,
				ReviewScore:     cached.ReviewScore,
			}, nil
		}
	}

	// Check rate limit
	if s.isRateLimited() {
		// Return partial data from stale cache if available
		if cached != nil {
			return &models.Game{
				AppID:           appID,
				Name:            cached.Name,
				HeaderImageURL:  s.imageCacheService.GetLocalImageURL(appID),
				CapsuleImageURL: fmt.Sprintf("%s/%d/capsule_231x87.jpg", steamCDNBaseURL, appID),
				Categories:      cached.GetCategories(),
				OwnerCount:      0,
				Owners:          []string{},
				IsFree:          cached.IsFree,
				PriceCents:      cached.PriceCents,
				OriginalCents:   cached.OriginalCents,
				DiscountPercent: cached.DiscountPercent,
				PriceFormatted:  cached.PriceFormatted,
				ReviewScore:     cached.ReviewScore,
			}, nil
		}
		return nil, fmt.Errorf("rate limited and no cache available")
	}

	// Fetch from Steam Store API
	storeData, err := s.fetchGameCategoriesFromStore(appID)
	if err != nil {
		// Cache the failure if it's a "game not found" error
		if strings.Contains(err.Error(), "game not found") || strings.Contains(err.Error(), "not accessible") {
			log.Printf("Pinned game (%d) appears to be unavailable - caching failure for %v", appID, failedFetchRetryDelay)
			if cacheErr := s.gameCacheRepo.UpsertWithStatus(appID, fmt.Sprintf("Unknown Game %d", appID), []string{}, nil, true); cacheErr != nil {
				log.Printf("Failed to cache failed fetch for pinned game %d: %v", appID, cacheErr)
			}
		}
		return nil, err
	}

	// Cache image using the header_image URL from Steam API
	if storeData.HeaderImageURL != "" {
		s.imageCacheService.CacheImageFromURLAsync(appID, storeData.HeaderImageURL)
	}

	// Save to DB cache
	priceInfo := &repository.GamePriceInfo{
		IsFree:          storeData.IsFree,
		PriceCents:      storeData.PriceCents,
		OriginalCents:   storeData.OriginalCents,
		DiscountPercent: storeData.DiscountPercent,
		PriceFormatted:  storeData.PriceFormatted,
		ReviewScore:     storeData.ReviewScore,
	}
	if err := s.gameCacheRepo.Upsert(appID, storeData.Name, storeData.Categories, priceInfo); err != nil {
		log.Printf("Failed to cache game %d: %v", appID, err)
	}

	return &models.Game{
		AppID:           appID,
		Name:            storeData.Name,
		HeaderImageURL:  s.imageCacheService.GetLocalImageURL(appID),
		CapsuleImageURL: fmt.Sprintf("%s/%d/capsule_231x87.jpg", steamCDNBaseURL, appID),
		Categories:      storeData.Categories,
		OwnerCount:      0,
		Owners:          []string{},
		IsFree:          storeData.IsFree,
		PriceCents:      storeData.PriceCents,
		OriginalCents:   storeData.OriginalCents,
		DiscountPercent: storeData.DiscountPercent,
		PriceFormatted:  storeData.PriceFormatted,
		ReviewScore:     storeData.ReviewScore,
	}, nil
}

// GetPinnedGameIDs returns the list of pinned game IDs
func (s *GameService) GetPinnedGameIDs() []int {
	return s.cfg.PinnedGameIDs
}

// PrefetchPinnedGames fetches and caches pinned games at startup
// This runs in the background and doesn't block startup
func (s *GameService) PrefetchPinnedGames() {
	pinnedIDs := s.cfg.PinnedGameIDs
	if len(pinnedIDs) == 0 {
		log.Println("[GameSync] No pinned games configured")
		return
	}

	log.Printf("[GameSync] Prefetching %d pinned games in background...", len(pinnedIDs))

	go func() {
		const delayBetweenRequests = 300 * time.Millisecond
		fetched := 0
		skipped := 0

		for _, appID := range pinnedIDs {
			// Check if already in cache
			cached, err := s.gameCacheRepo.GetByAppID(appID)
			if err == nil && cached != nil && !cached.IsStale(gameCacheMaxAge) && !cached.FetchFailed {
				log.Printf("[GameSync] Pinned game %d already cached: %s", appID, cached.Name)
				skipped++
				continue
			}

			// Check rate limit
			if s.isRateLimited() {
				log.Printf("[GameSync] Rate limited - stopping pinned game prefetch")
				break
			}

			// Fetch from Steam Store API
			storeData, err := s.fetchGameCategoriesFromStore(appID)
			if err != nil {
				log.Printf("[GameSync] Failed to prefetch pinned game %d: %v", appID, err)
				continue
			}

			// Cache the data
			priceInfo := &repository.GamePriceInfo{
				IsFree:          storeData.IsFree,
				PriceCents:      storeData.PriceCents,
				OriginalCents:   storeData.OriginalCents,
				DiscountPercent: storeData.DiscountPercent,
				PriceFormatted:  storeData.PriceFormatted,
				ReviewScore:     storeData.ReviewScore,
			}
			if err := s.gameCacheRepo.Upsert(appID, storeData.Name, storeData.Categories, priceInfo); err != nil {
				log.Printf("[GameSync] Failed to cache pinned game %d: %v", appID, err)
			}

			// Cache image
			if storeData.HeaderImageURL != "" {
				s.imageCacheService.CacheImageFromURLAsync(appID, storeData.HeaderImageURL)
			}

			log.Printf("[GameSync] Prefetched pinned game %d: %s", appID, storeData.Name)
			fetched++

			time.Sleep(delayBetweenRequests)
		}

		log.Printf("[GameSync] Pinned games prefetch complete: %d fetched, %d already cached", fetched, skipped)
	}()
}

// GetSyncStatus returns the current sync status
func (s *GameService) GetSyncStatus() (isSyncing bool, phase string, current string, processed, total int) {
	s.syncProgress.mu.RLock()
	defer s.syncProgress.mu.RUnlock()
	return s.syncProgress.isSyncing, s.syncProgress.phase, s.syncProgress.current, s.syncProgress.processed, s.syncProgress.total
}

// IsSyncing returns whether a background sync is in progress
func (s *GameService) IsSyncing() bool {
	s.syncProgress.mu.RLock()
	defer s.syncProgress.mu.RUnlock()
	return s.syncProgress.isSyncing
}

// setSyncProgress updates the sync progress
func (s *GameService) setSyncProgress(isSyncing bool, phase, current string, processed, total int) {
	s.syncProgress.mu.Lock()
	s.syncProgress.isSyncing = isSyncing
	s.syncProgress.phase = phase
	s.syncProgress.current = current
	s.syncProgress.processed = processed
	s.syncProgress.total = total
	s.syncProgress.mu.Unlock()
}

// GetMultiplayerGamesCached returns only cached games without triggering a sync
// This is fast and returns immediately
func (s *GameService) GetMultiplayerGamesCached() (*models.GamesResponse, bool, error) {
	// Check in-memory cache first
	if cached := s.cache.get(); cached != nil {
		return cached, false, nil // false = no sync needed
	}

	// Several clients can find the cache empty at once, for example all of them
	// after a sync. One builds the response, the others take its result.
	s.cache.buildMu.Lock()
	defer s.cache.buildMu.Unlock()
	if cached := s.cache.get(); cached != nil {
		return cached, false, nil
	}

	// Try to build response from DB cache only (no Steam API calls)
	games, needsSync, err := s.buildGamesFromCache()
	if err != nil {
		return nil, needsSync, err
	}

	// Update in-memory cache
	s.cache.mu.Lock()
	s.cache.games = games
	s.cache.expiresAt = time.Now().Add(5 * time.Minute)
	s.cache.mu.Unlock()

	return games, needsSync, nil
}

// buildGamesFromCache builds the games response using only DB-cached data (no Steam API calls)
func (s *GameService) buildGamesFromCache() (*models.GamesResponse, bool, error) {
	pinnedGameIDs := s.cfg.PinnedGameIDs
	needsSync := false

	// Load all game owners from DB
	ownersMap, err := s.gameOwnerRepo.GetAllOwnersGroupedByAppID()
	if err != nil {
		return nil, false, fmt.Errorf("failed to get game owners: %w", err)
	}

	// Load the game details in one query. A LAN party owns thousands of games,
	// and one query per game takes seconds.
	cachedGames, err := s.gameCacheRepo.GetAll()
	if err != nil {
		return nil, false, fmt.Errorf("failed to get cached games: %w", err)
	}
	cacheByID := make(map[int]*repository.GameCache, len(cachedGames))
	for i := range cachedGames {
		cacheByID[cachedGames[i].AppID] = &cachedGames[i]
	}

	// If no game owners in DB, we need a sync
	if len(ownersMap) == 0 {
		log.Printf("[GameSync] No game owners in DB, loading pinned games only")
		pinnedGames := s.loadPinnedGamesFromCache(cacheByID, &needsSync)
		// Enrich pinned games with custom metadata
		s.enrichGamesWithMetadata(pinnedGames)
		needsSync = true // Trigger sync to populate game owners
		return &models.GamesResponse{
			PinnedGames: pinnedGames,
			AllGames:    []models.Game{},
		}, needsSync, nil
	}

	log.Printf("[GameSync] Building games from DB cache, %d games with owners", len(ownersMap))

	// Build games from DB cache
	gameMap := make(map[int]*models.Game)

	for appID, owners := range ownersMap {
		cached := cacheByID[appID]
		if cached == nil {
			// Game not in cache - skip for now, will be fetched during sync
			needsSync = true
			continue
		}

		// Skip failed fetches (game doesn't exist on Steam)
		if cached.FetchFailed {
			continue
		}

		game := &models.Game{
			AppID:           appID,
			Name:            cached.Name,
			HeaderImageURL:  s.imageCacheService.GetLocalImageURL(appID),
			CapsuleImageURL: fmt.Sprintf("%s/%d/capsule_231x87.jpg", steamCDNBaseURL, appID),
			Categories:      cached.GetCategories(),
			OwnerCount:      len(owners),
			Owners:          owners,
			IsFree:          cached.IsFree,
			PriceCents:      cached.PriceCents,
			OriginalCents:   cached.OriginalCents,
			DiscountPercent: cached.DiscountPercent,
			PriceFormatted:  cached.PriceFormatted,
			ReviewScore:     cached.ReviewScore,
		}

		// Check if game data is stale
		if cached.IsStale(gameCacheMaxAge) {
			needsSync = true
		}

		gameMap[appID] = game
	}

	log.Printf("[GameSync] Loaded %d games from DB cache, needsSync: %v", len(gameMap), needsSync)

	// Filter for multiplayer games and build response
	var allGames []models.Game

	for _, game := range gameMap {
		if game.HasMultiplayerCategory() {
			s.imageCacheService.CacheImageAsync(game.AppID)
			for _, pinnedID := range pinnedGameIDs {
				if pinnedID == game.AppID {
					game.IsPinned = true
					break
				}
			}
			allGames = append(allGames, *game)
		}
	}

	log.Printf("[GameSync] After multiplayer filter: %d games", len(allGames))

	// Sort all games by owner count, then by name
	sort.Slice(allGames, func(i, j int) bool {
		if allGames[i].OwnerCount != allGames[j].OwnerCount {
			return allGames[i].OwnerCount > allGames[j].OwnerCount
		}
		return allGames[i].Name < allGames[j].Name
	})

	// Separate pinned games
	var pinnedGames []models.Game
	var unpinnedGames []models.Game

	for _, game := range allGames {
		if game.IsPinned {
			pinnedGames = append(pinnedGames, game)
		} else {
			unpinnedGames = append(unpinnedGames, game)
		}
	}

	// Add pinned games that might not be in any user's library
	for _, pinnedID := range pinnedGameIDs {
		found := false
		for _, g := range pinnedGames {
			if g.AppID == pinnedID {
				found = true
				break
			}
		}
		if !found {
			cached := cacheByID[pinnedID]
			if cached != nil && !cached.FetchFailed {
				game := models.Game{
					AppID:           pinnedID,
					Name:            cached.Name,
					HeaderImageURL:  s.imageCacheService.GetLocalImageURL(pinnedID),
					CapsuleImageURL: fmt.Sprintf("%s/%d/capsule_231x87.jpg", steamCDNBaseURL, pinnedID),
					Categories:      cached.GetCategories(),
					OwnerCount:      0,
					Owners:          []string{},
					IsPinned:        true,
					IsFree:          cached.IsFree,
					PriceCents:      cached.PriceCents,
					OriginalCents:   cached.OriginalCents,
					DiscountPercent: cached.DiscountPercent,
					PriceFormatted:  cached.PriceFormatted,
					ReviewScore:     cached.ReviewScore,
				}
				pinnedGames = append(pinnedGames, game)
			} else {
				needsSync = true // Pinned game needs to be fetched
			}
		}
	}

	// Sort pinned games by config order
	sort.Slice(pinnedGames, func(i, j int) bool {
		indexI := -1
		indexJ := -1
		for idx, id := range pinnedGameIDs {
			if id == pinnedGames[i].AppID {
				indexI = idx
			}
			if id == pinnedGames[j].AppID {
				indexJ = idx
			}
		}
		return indexI < indexJ
	})

	// Enrich games with custom metadata (e.g., max_players)
	s.enrichGamesWithMetadata(pinnedGames)
	s.enrichGamesWithMetadata(unpinnedGames)

	return &models.GamesResponse{
		PinnedGames: pinnedGames,
		AllGames:    unpinnedGames,
	}, needsSync, nil
}

// loadPinnedGamesFromCache builds the pinned games from the DB cache entries
func (s *GameService) loadPinnedGamesFromCache(cacheByID map[int]*repository.GameCache, needsSync *bool) []models.Game {
	pinnedGameIDs := s.cfg.PinnedGameIDs
	var pinnedGames []models.Game

	for _, pinnedID := range pinnedGameIDs {
		cached := cacheByID[pinnedID]
		if cached != nil && !cached.FetchFailed {
			game := models.Game{
				AppID:           pinnedID,
				Name:            cached.Name,
				HeaderImageURL:  s.imageCacheService.GetLocalImageURL(pinnedID),
				CapsuleImageURL: fmt.Sprintf("%s/%d/capsule_231x87.jpg", steamCDNBaseURL, pinnedID),
				Categories:      cached.GetCategories(),
				OwnerCount:      0,
				Owners:          []string{},
				IsPinned:        true,
				IsFree:          cached.IsFree,
				PriceCents:      cached.PriceCents,
				OriginalCents:   cached.OriginalCents,
				DiscountPercent: cached.DiscountPercent,
				PriceFormatted:  cached.PriceFormatted,
				ReviewScore:     cached.ReviewScore,
			}
			pinnedGames = append(pinnedGames, game)
			log.Printf("[GameSync] Loaded pinned game from cache: %s (%d)", cached.Name, pinnedID)
		} else {
			log.Printf("[GameSync] Pinned game %d not in cache, needs sync", pinnedID)
			*needsSync = true
		}
	}

	return pinnedGames
}

// SyncGames triggers a sync for all games that need updating
// This can be called at any time - it checks the DB for games with stale/missing data
func (s *GameService) SyncGames(progressCallback SyncProgressCallback) {
	s.TriggerSyncIfNeeded(progressCallback)
}

// RegisterUserGames records a user's games in the cache and triggers sync if needed
// This is called when a new user registers - their games are added to the DB
// and a sync is triggered to fetch missing data
func (s *GameService) RegisterUserGames(steamID string, progressCallback SyncProgressCallback) {
	go func() {
		log.Printf("GameService: Registering games for new user %s", steamID)

		// Fetch new user's game library from Steam
		userGames, err := s.fetchUserGames(steamID)
		if err != nil {
			log.Printf("GameService: Failed to fetch games for new user %s: %v", steamID, err)
			return
		}

		if len(userGames) == 0 {
			log.Printf("GameService: New user %s has no games", steamID)
			return
		}

		log.Printf("GameService: New user %s has %d games, inserting into cache", steamID, len(userGames))

		// Insert all games into cache (without overwriting existing data)
		// Games that already exist will be skipped
		newGames := 0
		for _, g := range userGames {
			err := s.gameCacheRepo.InsertIfNotExists(g.AppID, g.Name)
			if err != nil {
				log.Printf("GameService: Failed to insert game %d: %v", g.AppID, err)
			} else {
				newGames++
			}
		}

		log.Printf("GameService: Inserted %d games for user %s", newGames, steamID)

		// Invalidate response cache so new user's ownership is reflected
		s.InvalidateCache()

		// Now trigger a sync to fetch missing data
		s.TriggerSyncIfNeeded(progressCallback)
	}()
}

// TriggerSyncIfNeeded checks if there are games that need syncing and starts a sync
func (s *GameService) TriggerSyncIfNeeded(progressCallback SyncProgressCallback) {
	// Check if sync is already running
	s.syncProgress.mu.RLock()
	isSyncing := s.syncProgress.isSyncing
	s.syncProgress.mu.RUnlock()

	if isSyncing {
		log.Println("GameService: Sync already in progress, skipping")
		return
	}

	// Check if there are games needing sync
	count, err := s.gameCacheRepo.CountGamesNeedingSync(gameCacheMaxAge, failedFetchRetryDelay)
	if err != nil {
		log.Printf("GameService: Failed to count games needing sync: %v", err)
		return
	}

	if count == 0 {
		log.Println("GameService: No games need syncing")
		if progressCallback != nil {
			progressCallback("complete", "", 0, 0)
		}
		return
	}

	log.Printf("GameService: %d games need syncing, starting sync", count)
	s.runSync(progressCallback)
}

// runSync performs the actual sync work
func (s *GameService) runSync(progressCallback SyncProgressCallback) {
	// Set syncing state
	s.syncProgress.mu.Lock()
	if s.syncProgress.isSyncing {
		s.syncProgress.mu.Unlock()
		log.Println("GameService: Sync already in progress, skipping")
		return
	}
	s.syncProgress.isSyncing = true
	s.syncProgress.mu.Unlock()

	go func() {
		defer func() {
			s.setSyncProgress(false, "", "", 0, 0)
		}()

		log.Println("GameService: Starting sync")

		// Get all games that need syncing
		gamesToSync, err := s.gameCacheRepo.GetGamesNeedingSync(gameCacheMaxAge, failedFetchRetryDelay)
		if err != nil {
			log.Printf("GameService: Failed to get games needing sync: %v", err)
			return
		}

		if len(gamesToSync) == 0 {
			log.Println("GameService: No games to sync")
			if progressCallback != nil {
				progressCallback("complete", "", 0, 0)
			}
			return
		}

		// Convert to models.Game for the fetch function
		var games []*models.Game
		for _, g := range gamesToSync {
			games = append(games, &models.Game{
				AppID: g.AppID,
				Name:  g.Name,
			})
		}

		totalToFetch := len(games)
		log.Printf("GameService: Syncing %d games", totalToFetch)

		s.setSyncProgress(true, "fetching_categories", "", 0, totalToFetch)
		if progressCallback != nil {
			progressCallback("fetching_categories", "", 0, totalToFetch)
		}

		// Fetch game data with progress reporting
		updated := s.fetchGameCategoriesWithProgress(games, func(processed int, currentGame string) {
			s.setSyncProgress(true, "fetching_categories", currentGame, processed, totalToFetch)
			if progressCallback != nil {
				progressCallback("fetching_categories", currentGame, processed, totalToFetch)
			}
		})

		// Invalidate response cache
		s.InvalidateCache()

		// Count multiplayer games
		multiplayerCount := 0
		for _, game := range games {
			if game.HasMultiplayerCategory() {
				multiplayerCount++
			}
		}

		log.Printf("GameService: Sync batch complete. Updated %d of %d games (%d multiplayer)", updated, totalToFetch, multiplayerCount)

		// Another round only makes sense if this one got somewhere. Games that
		// failed with a transient error stay due and are retried by the next
		// trigger; starting over at once would only repeat the same failures.
		if s.isRateLimited() {
			log.Println("GameService: Rate limited - stopping sync, remaining games are retried later")
			if progressCallback != nil {
				progressCallback("complete", "", multiplayerCount, totalToFetch)
			}
			return
		}
		if updated == 0 {
			log.Println("GameService: No game could be updated - stopping sync, remaining games are retried later")
			if progressCallback != nil {
				progressCallback("complete", "", multiplayerCount, totalToFetch)
			}
			return
		}

		// Check if there are more games to sync (new users may have joined during sync)
		remainingCount, err := s.gameCacheRepo.CountGamesNeedingSync(gameCacheMaxAge, failedFetchRetryDelay)
		if err != nil {
			log.Printf("GameService: Failed to count remaining games: %v", err)
		} else if remainingCount > 0 {
			log.Printf("GameService: %d more games need syncing, continuing...", remainingCount)
			// Reset sync state and continue
			s.syncProgress.mu.Lock()
			s.syncProgress.isSyncing = false
			s.syncProgress.mu.Unlock()
			// Recursive call to sync remaining games
			s.runSync(progressCallback)
			return
		}

		log.Println("GameService: All games synced")
		if progressCallback != nil {
			progressCallback("complete", "", multiplayerCount, totalToFetch)
		}
	}()
}

// fetchGameCategoriesWithProgress fetches categories with progress callback.
// It returns how many games got a new cache entry, either with data or as a
// recorded failure; games that failed with a transient error are not counted.
func (s *GameService) fetchGameCategoriesWithProgress(games []*models.Game, progressCallback func(processed int, currentGame string)) int {
	if len(games) == 0 {
		return 0
	}

	if s.isRateLimited() {
		log.Printf("Skipping Steam Store API calls - rate limited until %v", s.rateLimiter.pausedUntil)
		return 0
	}

	const delayBetweenRequests = 300 * time.Millisecond
	updated := 0

	for i, game := range games {
		if s.isRateLimited() {
			log.Printf("Rate limit hit - stopping category fetches")
			return updated
		}

		if progressCallback != nil {
			progressCallback(i, game.Name)
		}

		storeData, err := s.fetchGameCategoriesFromStore(game.AppID)
		if err != nil {
			log.Printf("Could not fetch data for %s (%d): %v", game.Name, game.AppID, err)

			if strings.Contains(err.Error(), "game not found") || strings.Contains(err.Error(), "not accessible") {
				log.Printf("Game %s (%d) appears to be unavailable - caching failure", game.Name, game.AppID)
				if cacheErr := s.gameCacheRepo.UpsertWithStatus(game.AppID, game.Name, []string{}, nil, true); cacheErr != nil {
					log.Printf("Failed to cache failed fetch for game %d: %v", game.AppID, cacheErr)
				} else {
					updated++
				}
			}
			// Keep the same spacing after a failure as after a success, so a
			// failing Store is not hit back to back.
			if !s.isRateLimited() {
				time.Sleep(delayBetweenRequests)
			}
			continue
		}

		game.Categories = storeData.Categories
		if storeData.Name != "" {
			game.Name = storeData.Name
		}
		game.IsFree = storeData.IsFree
		game.PriceCents = storeData.PriceCents
		game.OriginalCents = storeData.OriginalCents
		game.DiscountPercent = storeData.DiscountPercent
		game.PriceFormatted = storeData.PriceFormatted
		game.ReviewScore = storeData.ReviewScore

		// Newer games have no image under the old CDN path, only under this URL
		if storeData.HeaderImageURL != "" && s.imageCacheService != nil {
			s.imageCacheService.CacheImageFromURLAsync(game.AppID, storeData.HeaderImageURL)
		}

		// Save to DB cache
		priceInfo := &repository.GamePriceInfo{
			IsFree:          storeData.IsFree,
			PriceCents:      storeData.PriceCents,
			OriginalCents:   storeData.OriginalCents,
			DiscountPercent: storeData.DiscountPercent,
			PriceFormatted:  storeData.PriceFormatted,
			ReviewScore:     storeData.ReviewScore,
		}
		if err := s.gameCacheRepo.Upsert(game.AppID, game.Name, storeData.Categories, priceInfo); err != nil {
			log.Printf("Failed to cache game %d: %v", game.AppID, err)
		} else {
			updated++
		}

		time.Sleep(delayBetweenRequests)
	}

	if progressCallback != nil {
		progressCallback(len(games), "")
	}
	return updated
}

// Helper function to check if a slice contains a string
func containsString(slice []string, item string) bool {
	for _, s := range slice {
		if strings.EqualFold(s, item) {
			return true
		}
	}
	return false
}
