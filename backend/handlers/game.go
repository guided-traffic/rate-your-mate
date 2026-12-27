package handlers

import (
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/guided-traffic/rate-your-mate/backend/auth"
	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
	"github.com/guided-traffic/rate-your-mate/backend/services"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

const (
	// Cooldown period for refreshing user games
	userGamesRefreshCooldown = 5 * time.Minute

	// How long browsers keep a game image
	gameImageMaxAge = 24 * time.Hour
)

// GameHandler handles game-related HTTP requests
type GameHandler struct {
	gameService       *services.GameService
	imageCacheService *services.ImageCacheService
	gameCacheRepo     *repository.GameCacheRepository
	highlightRepo     *repository.HighlightedGameRepository
	userRepo          *repository.UserRepository
	cfg               *config.Config
	wsHub             *websocket.Hub

	// highlightMu keeps the order of highlight broadcasts equal to the order
	// of the writes, so the last message clients get is the stored state.
	highlightMu sync.Mutex
}

// NewGameHandler creates a new game handler
func NewGameHandler(gameService *services.GameService, imageCacheService *services.ImageCacheService, gameCacheRepo *repository.GameCacheRepository, highlightRepo *repository.HighlightedGameRepository, userRepo *repository.UserRepository, cfg *config.Config, wsHub *websocket.Hub) *GameHandler {
	return &GameHandler{
		gameService:       gameService,
		imageCacheService: imageCacheService,
		gameCacheRepo:     gameCacheRepo,
		highlightRepo:     highlightRepo,
		userRepo:          userRepo,
		cfg:               cfg,
		wsHub:             wsHub,
	}
}

// GetMultiplayerGames returns all multiplayer games owned by players
// GET /api/v1/games
func (h *GameHandler) GetMultiplayerGames(c *gin.Context) {
	// First, return cached data immediately
	games, needsSync, err := h.gameService.GetMultiplayerGamesCached()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to fetch games",
		})
		return
	}

	// Check current sync status
	isSyncing, phase, currentGame, processed, total := h.gameService.GetSyncStatus()

	// Highlights are decoration: without them the list is still served, and
	// null tells the client to keep what it has.
	highlighted, err := h.highlightRepo.GetAll()
	if err != nil {
		log.Printf("Failed to load highlighted games: %v", err)
	}

	// Return response with sync status
	c.JSON(http.StatusOK, gin.H{
		"pinned_games":        games.PinnedGames,
		"all_games":           games.AllGames,
		"highlighted_app_ids": highlighted,
		"player_highlight": gin.H{
			"primary":   h.cfg.PlayerHighlightPrimary,
			"secondary": h.cfg.PlayerHighlightSecondary,
		},
		"sync_status": gin.H{
			"needs_sync":   needsSync && !isSyncing,
			"is_syncing":   isSyncing,
			"phase":        phase,
			"current_game": currentGame,
			"processed":    processed,
			"total":        total,
		},
	})
}

// StartBackgroundSync triggers a background sync for game data
// POST /api/v1/games/sync
func (h *GameHandler) StartBackgroundSync(c *gin.Context) {
	if h.gameService.IsSyncing() {
		c.JSON(http.StatusConflict, gin.H{
			"message": "Sync already in progress",
		})
		return
	}

	// Start sync with WebSocket progress updates
	h.gameService.SyncGames(func(phase string, currentGame string, processed, total int) {
		percentage := 0
		if total > 0 {
			percentage = (processed * 100) / total
		}

		if phase == "complete" {
			h.wsHub.BroadcastGamesSyncComplete(processed)
		} else {
			h.wsHub.BroadcastGamesSyncProgress(&websocket.GamesSyncProgressPayload{
				Phase:          phase,
				CurrentGame:    currentGame,
				ProcessedCount: processed,
				TotalCount:     total,
				Percentage:     percentage,
			})
		}
	})

	c.JSON(http.StatusAccepted, gin.H{
		"message": "Background sync started",
	})
}

// GetSyncStatus returns the current sync status
// GET /api/v1/games/sync/status
func (h *GameHandler) GetSyncStatus(c *gin.Context) {
	isSyncing, phase, currentGame, processed, total := h.gameService.GetSyncStatus()

	percentage := 0
	if total > 0 {
		percentage = (processed * 100) / total
	}

	c.JSON(http.StatusOK, gin.H{
		"is_syncing":   isSyncing,
		"phase":        phase,
		"current_game": currentGame,
		"processed":    processed,
		"total":        total,
		"percentage":   percentage,
	})
}

// RefreshGames invalidates the cache and returns fresh game data
// POST /api/v1/games/refresh
func (h *GameHandler) RefreshGames(c *gin.Context) {
	h.gameService.InvalidateCache()

	games, err := h.gameService.GetMultiplayerGames()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to refresh games",
		})
		return
	}

	c.JSON(http.StatusOK, games)
}

// InvalidateDBCache invalidates the database cache, forcing a re-fetch from Steam
// POST /api/v1/admin/games/invalidate-cache
func (h *GameHandler) InvalidateDBCache(c *gin.Context) {
	// Check admin permission
	claims, exists := c.Get("claims")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	jwtClaims := claims.(*auth.Claims)
	if !h.cfg.IsAdmin(jwtClaims.SteamID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Admin access required"})
		return
	}

	// Invalidate DB cache
	if err := h.gameCacheRepo.InvalidateAll(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to invalidate cache",
		})
		return
	}

	// Also invalidate in-memory cache
	h.gameService.InvalidateCache()

	c.JSON(http.StatusOK, gin.H{
		"message": "Game cache invalidated. Games will be re-fetched from Steam on next request.",
	})
}

// SetHighlightRequest represents the request body for PUT /admin/games/:app_id/highlight
type SetHighlightRequest struct {
	Highlighted *bool `json:"highlighted" binding:"required"`
}

// SetHighlight highlights a game for all players or removes its highlight.
// Access is checked by the admin middleware.
// PUT /api/v1/admin/games/:app_id/highlight
func (h *GameHandler) SetHighlight(c *gin.Context) {
	appID, err := strconv.Atoi(c.Param("app_id"))
	if err != nil || appID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid app ID"})
		return
	}
	var req SetHighlightRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "highlighted must be true or false"})
		return
	}

	// Only known games can be highlighted; removing always works, also for a
	// game that has left the cache.
	if *req.Highlighted {
		game, err := h.gameCacheRepo.GetByAppID(appID)
		if err != nil {
			log.Printf("Failed to look up game %d: %v", appID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update highlight"})
			return
		}
		if game == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Game not found"})
			return
		}
	}

	appIDs, err := h.storeHighlight(appID, *req.Highlighted)
	if err != nil {
		log.Printf("Failed to update highlight: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update highlight"})
		return
	}
	c.JSON(http.StatusOK, websocket.GamesHighlightPayload{AppIDs: appIDs})
}

// storeHighlight saves the change and broadcasts the resulting full list.
func (h *GameHandler) storeHighlight(appID int, highlighted bool) ([]int, error) {
	h.highlightMu.Lock()
	defer h.highlightMu.Unlock()

	if err := h.highlightRepo.Set(appID, highlighted); err != nil {
		return nil, err
	}
	appIDs, err := h.highlightRepo.GetAll()
	if err != nil {
		return nil, err
	}
	h.wsHub.BroadcastGamesHighlight(appIDs)
	return appIDs, nil
}

// ServeGameImage serves a cached game image
// GET /api/v1/games/images/:filename
func (h *GameHandler) ServeGameImage(c *gin.Context) {
	filename := c.Param("filename")

	// Validate filename format (must be <appid>.jpg)
	if !strings.HasSuffix(filename, ".jpg") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid image format"})
		return
	}

	// Extract app ID from filename
	appIDStr := strings.TrimSuffix(filename, ".jpg")
	appID, err := strconv.Atoi(appIDStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid app ID"})
		return
	}

	// Check if image exists locally
	imagePath := h.imageCacheService.GetImagePath(appID)

	// If not cached, try to cache it now
	if !h.imageCacheService.HasImage(appID) {
		if !h.imageCacheService.CacheImage(appID) {
			// Redirect to Steam CDN as fallback. Kept only until the next
			// download attempt, so that a repaired image shows up.
			c.Header("Cache-Control", maxAge(services.ImageRetryDelay))
			c.Redirect(http.StatusTemporaryRedirect, h.imageCacheService.GetSteamImageURL(appID))
			return
		}
	}

	// Serve the cached image
	c.Header("Cache-Control", maxAge(gameImageMaxAge))
	c.File(filepath.Clean(imagePath))
}

// maxAge returns the Cache-Control value that lets browsers keep a response for d.
func maxAge(d time.Duration) string {
	return fmt.Sprintf("public, max-age=%d", int(d.Seconds()))
}

// RefreshMyGames refreshes the current user's game library from Steam
// POST /api/v1/games/refresh-my-games
func (h *GameHandler) RefreshMyGames(c *gin.Context) {
	// Get user from JWT claims
	claims, exists := c.Get("claims")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	jwtClaims := claims.(*auth.Claims)
	steamID := jwtClaims.SteamID

	// Get user from DB to check cooldown
	user, err := h.userRepo.GetBySteamID(steamID)
	if err != nil || user == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get user"})
		return
	}

	// Check cooldown
	if user.LastGamesRefreshAt != nil {
		timeSinceLastRefresh := time.Since(*user.LastGamesRefreshAt)
		if timeSinceLastRefresh < userGamesRefreshCooldown {
			remainingCooldown := userGamesRefreshCooldown - timeSinceLastRefresh
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error":             "Refresh on cooldown",
				"remaining_seconds": int(remainingCooldown.Seconds()),
				"cooldown_ends_at":  user.LastGamesRefreshAt.Add(userGamesRefreshCooldown),
			})
			return
		}
	}

	// Refresh user's games
	gameCount, err := h.gameService.RefreshUserGames(steamID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to refresh games"})
		return
	}

	// Update last refresh timestamp
	if err := h.userRepo.UpdateLastGamesRefresh(user.ID); err != nil {
		// Log but don't fail the request
		c.JSON(http.StatusOK, gin.H{
			"message":    "Games refreshed successfully",
			"game_count": gameCount,
			"warning":    "Failed to update refresh timestamp",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":         "Games refreshed successfully",
		"game_count":      gameCount,
		"next_refresh_at": time.Now().Add(userGamesRefreshCooldown),
	})
}
