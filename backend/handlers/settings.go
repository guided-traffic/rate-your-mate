package handlers

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/middleware"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

// SettingsHandler handles admin settings endpoints
type SettingsHandler struct {
	cfg      *config.Config
	wsHub    *websocket.Hub
	userRepo *repository.UserRepository
	voteRepo *repository.VoteRepository
	settings *repository.SettingsRepository

	// updateMu serializes UpdateSettings, so that the stored settings and the
	// runtime settings end up the same.
	updateMu sync.Mutex
}

// NewSettingsHandler creates a new settings handler
func NewSettingsHandler(cfg *config.Config, wsHub *websocket.Hub, userRepo *repository.UserRepository, voteRepo *repository.VoteRepository, settings *repository.SettingsRepository) *SettingsHandler {
	return &SettingsHandler{
		cfg:      cfg,
		wsHub:    wsHub,
		userRepo: userRepo,
		voteRepo: voteRepo,
		settings: settings,
	}
}

// GetSettingsRequest represents the response for GET /settings
type GetSettingsResponse struct {
	VotingStart            *string `json:"voting_start,omitempty"` // RFC3339, null if voting is not limited to a time window
	VotingEnd              *string `json:"voting_end,omitempty"`
	CreditIntervalMinutes  int     `json:"credit_interval_minutes"`
	CreditMax              int     `json:"credit_max"`
	VotingPaused           bool    `json:"voting_paused"`
	VoteVisibilityMode     string  `json:"vote_visibility_mode"` // "user_choice", "all_secret", "all_public"
	MinVotesForRanking     int     `json:"min_votes_for_ranking"`
	NegativeVotingDisabled bool    `json:"negative_voting_disabled"`
	CountdownTarget        *string `json:"countdown_target,omitempty"` // RFC3339 formatted time, null if not set
}

// UpdateSettingsRequest represents the request body for PUT /settings
type UpdateSettingsRequest struct {
	CreditIntervalMinutes  *int    `json:"credit_interval_minutes"`
	CreditMax              *int    `json:"credit_max"`
	VotingPaused           *bool   `json:"voting_paused"`
	VoteVisibilityMode     *string `json:"vote_visibility_mode"` // "user_choice", "all_secret", "all_public"
	MinVotesForRanking     *int    `json:"min_votes_for_ranking"`
	NegativeVotingDisabled *bool   `json:"negative_voting_disabled"`
	CountdownTarget        *string `json:"countdown_target"` // RFC3339 formatted time, empty string to clear
	VotingStart            *string `json:"voting_start"`     // RFC3339, only together with voting_end; both empty to clear
	VotingEnd              *string `json:"voting_end"`
}

// VotingStatusResponse represents the response for GET /voting-status
type VotingStatusResponse struct {
	VotingPaused           bool    `json:"voting_paused"`
	VotingStart            *string `json:"voting_start,omitempty"` // RFC3339, null if voting is not limited to a time window
	VotingEnd              *string `json:"voting_end,omitempty"`
	NegativeVotingDisabled bool    `json:"negative_voting_disabled"`
	NegativeVoteMaxPoints  int     `json:"negative_vote_max_points"`
	NegativeVoteCost       int     `json:"negative_vote_cost"`         // Credits per point
	CountdownTarget        *string `json:"countdown_target,omitempty"` // RFC3339 formatted time, null if not set
}

// CountdownResponse represents the response for GET /countdown (public endpoint)
type CountdownResponse struct {
	CountdownTarget *string `json:"countdown_target,omitempty"` // RFC3339 formatted time, null if not set
}

// formatCountdown returns the countdown target as RFC3339, or nil if unset.
func formatCountdown(target time.Time) *string {
	if target.IsZero() {
		return nil
	}
	formatted := target.Format(time.RFC3339)
	return &formatted
}

func settingsResponse(rt config.RuntimeSettings) GetSettingsResponse {
	votingStart, votingEnd := rt.FormatVotingWindow()
	return GetSettingsResponse{
		VotingStart:            votingStart,
		VotingEnd:              votingEnd,
		CreditIntervalMinutes:  rt.CreditIntervalMinutes,
		CreditMax:              rt.CreditMax,
		VotingPaused:           rt.VotingPaused,
		VoteVisibilityMode:     rt.VoteVisibilityMode,
		MinVotesForRanking:     rt.MinVotesForRanking,
		NegativeVotingDisabled: rt.NegativeVotingDisabled,
		CountdownTarget:        formatCountdown(rt.CountdownTarget),
	}
}

// GetCountdown returns only the countdown target (public endpoint for login page)
// GET /api/v1/countdown
func (h *SettingsHandler) GetCountdown(c *gin.Context) {
	c.JSON(http.StatusOK, CountdownResponse{
		CountdownTarget: formatCountdown(h.cfg.Runtime().CountdownTarget),
	})
}

// GetVotingStatus returns what the voting page needs to know (for non-admin users)
// GET /api/v1/voting-status
func (h *SettingsHandler) GetVotingStatus(c *gin.Context) {
	rt := h.cfg.Runtime()
	votingStart, votingEnd := rt.FormatVotingWindow()
	c.JSON(http.StatusOK, VotingStatusResponse{
		VotingStart:            votingStart,
		VotingEnd:              votingEnd,
		VotingPaused:           rt.VotingPaused,
		NegativeVotingDisabled: rt.NegativeVotingDisabled,
		NegativeVoteMaxPoints:  h.cfg.NegativeVoteMaxPoints,
		NegativeVoteCost:       h.cfg.NegativeVoteCost,
		CountdownTarget:        formatCountdown(rt.CountdownTarget),
	})
}

// GetSettings returns the current settings
// GET /api/v1/admin/settings
func (h *SettingsHandler) GetSettings(c *gin.Context) {
	c.JSON(http.StatusOK, settingsResponse(h.cfg.Runtime()))
}

var validVisibilityModes = map[string]bool{"user_choice": true, "all_secret": true, "all_public": true}

// validateSettingsRequest checks every field of req and returns the first
// error message, or "" if the whole request is valid. It also returns the
// parsed countdown target.
func validateSettingsRequest(req *UpdateSettingsRequest) (string, time.Time) {
	if req.CreditIntervalMinutes != nil && (*req.CreditIntervalMinutes < 1 || *req.CreditIntervalMinutes > 60) {
		return "credit_interval_minutes must be between 1 and 60", time.Time{}
	}
	if req.CreditMax != nil && (*req.CreditMax < 1 || *req.CreditMax > 100) {
		return "credit_max must be between 1 and 100", time.Time{}
	}
	if req.VoteVisibilityMode != nil && !validVisibilityModes[*req.VoteVisibilityMode] {
		return "vote_visibility_mode must be 'user_choice', 'all_secret', or 'all_public'", time.Time{}
	}
	if req.MinVotesForRanking != nil && (*req.MinVotesForRanking < 0 || *req.MinVotesForRanking > 1000) {
		return "min_votes_for_ranking must be between 0 and 1000", time.Time{}
	}
	var countdown time.Time
	if req.CountdownTarget != nil && *req.CountdownTarget != "" {
		parsed, err := time.Parse(time.RFC3339, *req.CountdownTarget)
		if err != nil {
			return "countdown_target must be in RFC3339 format (e.g., 2024-12-31T18:00:00Z)", time.Time{}
		}
		countdown = parsed
	}
	return "", countdown
}

// parseVotingWindow returns the voting window of req, two zero times if it is
// to be removed, or an error message.
func parseVotingWindow(req *UpdateSettingsRequest) (start, end time.Time, msg string) {
	if req.VotingStart == nil && req.VotingEnd == nil {
		return time.Time{}, time.Time{}, ""
	}
	if req.VotingStart == nil || req.VotingEnd == nil || (*req.VotingStart == "") != (*req.VotingEnd == "") {
		return time.Time{}, time.Time{}, "voting_start and voting_end must be set together"
	}
	if *req.VotingStart == "" {
		return time.Time{}, time.Time{}, ""
	}
	start, err := time.Parse(time.RFC3339, *req.VotingStart)
	if err == nil {
		end, err = time.Parse(time.RFC3339, *req.VotingEnd)
	}
	if err != nil {
		return time.Time{}, time.Time{}, "voting_start and voting_end must be in RFC3339 format (e.g., 2024-12-31T18:00:00Z)"
	}
	if !end.After(start) {
		return time.Time{}, time.Time{}, "voting_end must be after voting_start"
	}
	return start, end, ""
}

// storeSettings stores the settings of req that have to survive a restart. It
// runs before they apply, so that a failure is reported to the admin.
func (h *SettingsHandler) storeSettings(req *UpdateSettingsRequest, votingStart, votingEnd, pausedAt time.Time) error {
	if req.VotingStart != nil {
		if err := h.settings.SetVotingWindow(votingStart, votingEnd); err != nil {
			return err
		}
	}
	if req.VotingPaused != nil {
		if err := h.settings.SetVotingPausedAt(pausedAt); err != nil {
			return err
		}
	}
	if req.VoteVisibilityMode != nil {
		if err := h.settings.SetVoteVisibilityMode(*req.VoteVisibilityMode); err != nil {
			return err
		}
	}
	return nil
}

// UpdateSettings updates the settings (admin only). The request is validated
// as a whole first; a rejected request changes nothing.
// PUT /api/v1/admin/settings
func (h *SettingsHandler) UpdateSettings(c *gin.Context) {
	var req UpdateSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid request body",
		})
		return
	}

	msg, countdown := validateSettingsRequest(&req)
	if msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}
	votingStart, votingEnd, msg := parseVotingWindow(&req)
	if msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}

	h.updateMu.Lock()
	defer h.updateMu.Unlock()

	// Pausing again does not restart a running pause: its whole length must
	// not count towards credits
	var pausedAt time.Time
	if req.VotingPaused != nil && *req.VotingPaused {
		pausedAt = time.Now()
		if rt := h.cfg.Runtime(); rt.VotingPaused && !rt.VotingPausedAt.IsZero() {
			pausedAt = rt.VotingPausedAt
		}
	}

	if err := h.storeSettings(&req, votingStart, votingEnd, pausedAt); err != nil {
		log.Printf("Error storing settings: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to store settings",
		})
		return
	}

	updated := false
	var resumed bool
	var pauseDuration time.Duration
	rt := h.cfg.UpdateRuntime(func(r *config.RuntimeSettings) {
		if req.CreditIntervalMinutes != nil {
			r.CreditIntervalMinutes = *req.CreditIntervalMinutes
			updated = true
		}
		if req.CreditMax != nil {
			r.CreditMax = *req.CreditMax
			updated = true
		}
		if req.VotingPaused != nil {
			wasAlreadyPaused := r.VotingPaused
			r.VotingPaused = *req.VotingPaused
			updated = true
			if *req.VotingPaused {
				r.VotingPausedAt = pausedAt
			} else if wasAlreadyPaused && !r.VotingPausedAt.IsZero() {
				// Voting is being resumed: the pause must not count towards credits
				resumed = true
				pauseDuration = time.Since(r.VotingPausedAt)
				r.VotingPausedAt = time.Time{}
			}
		}
		if req.VoteVisibilityMode != nil {
			r.VoteVisibilityMode = *req.VoteVisibilityMode
			updated = true
		}
		if req.MinVotesForRanking != nil {
			r.MinVotesForRanking = *req.MinVotesForRanking
			updated = true
		}
		if req.NegativeVotingDisabled != nil {
			r.NegativeVotingDisabled = *req.NegativeVotingDisabled
			updated = true
		}
		if req.VotingStart != nil {
			r.VotingStart, r.VotingEnd = votingStart, votingEnd
			updated = true
		}
		if req.CountdownTarget != nil {
			// An empty string clears the countdown
			r.CountdownTarget = countdown
			updated = true
		}
	})

	if updated {
		log.Printf("Admin updated settings: interval=%d max=%d paused=%v visibility=%s min_votes=%d negative_disabled=%v countdown=%v voting_start=%v voting_end=%v",
			rt.CreditIntervalMinutes, rt.CreditMax, rt.VotingPaused, rt.VoteVisibilityMode, rt.MinVotesForRanking, rt.NegativeVotingDisabled, rt.CountdownTarget, rt.VotingStart, rt.VotingEnd)
	}

	if resumed {
		// Shift all users' last_credit_at forward by the pause duration so
		// they don't accumulate time during the pause
		log.Printf("Admin resumed voting after %v pause", pauseDuration)
		if err := h.userRepo.ShiftAllLastCreditAt(pauseDuration); err != nil {
			log.Printf("Warning: Failed to shift last_credit_at times: %v", err)
		} else {
			log.Printf("Shifted all users' last_credit_at forward by %v", pauseDuration)
		}
	}

	// Broadcast settings change to all connected clients
	if updated {
		start, end := rt.FormatVotingWindow()
		h.wsHub.BroadcastSettingsUpdate(&websocket.SettingsPayload{
			VotingStart:            start,
			VotingEnd:              end,
			CreditIntervalMinutes:  rt.CreditIntervalMinutes,
			CreditMax:              rt.CreditMax,
			VotingPaused:           rt.VotingPaused,
			VoteVisibilityMode:     rt.VoteVisibilityMode,
			NegativeVotingDisabled: rt.NegativeVotingDisabled,
			CountdownTarget:        formatCountdown(rt.CountdownTarget),
		})
	}

	c.JSON(http.StatusOK, settingsResponse(rt))
}

// ResetAllCreditsResponse represents the response for POST /admin/credits/reset
type ResetAllCreditsResponse struct {
	Message       string `json:"message"`
	UsersAffected int64  `json:"users_affected"`
}

// GiveEveryoneCreditResponse represents the response for POST /admin/credits/give
type GiveEveryoneCreditResponse struct {
	Message       string `json:"message"`
	UsersAffected int64  `json:"users_affected"`
}

// ResetAllCredits sets all users' credits to 0
// POST /api/v1/admin/credits/reset
func (h *SettingsHandler) ResetAllCredits(c *gin.Context) {
	usersAffected, err := h.userRepo.ResetAllCredits()
	if err != nil {
		log.Printf("Error resetting all credits: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to reset credits",
		})
		return
	}

	log.Printf("Admin reset all credits - %d users affected", usersAffected)

	// Broadcast credit reset to all connected clients
	h.wsHub.BroadcastCreditsReset()

	c.JSON(http.StatusOK, ResetAllCreditsResponse{
		Message:       "Alle Credits wurden auf 0 gesetzt",
		UsersAffected: usersAffected,
	})
}

// GiveEveryoneCredit gives each user 1 credit
// POST /api/v1/admin/credits/give
func (h *SettingsHandler) GiveEveryoneCredit(c *gin.Context) {
	usersAffected, err := h.userRepo.GiveEveryoneCredit(h.cfg.Runtime().CreditMax)
	if err != nil {
		log.Printf("Error giving everyone credit: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to give credits",
		})
		return
	}

	log.Printf("Admin gave everyone a credit - %d users affected", usersAffected)

	// Broadcast credit update to all connected clients
	h.wsHub.BroadcastCreditsGiven()

	c.JSON(http.StatusOK, GiveEveryoneCreditResponse{
		Message:       "Jedem Spieler wurde 1 Credit gegeben",
		UsersAffected: usersAffected,
	})
}

// AdminMiddleware checks if the current user is an admin
func (h *SettingsHandler) AdminMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := middleware.GetClaims(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Not authenticated",
			})
			c.Abort()
			return
		}

		if !h.cfg.IsAdmin(claims.SteamID) {
			c.JSON(http.StatusForbidden, gin.H{
				"error": "Admin access required",
			})
			c.Abort()
			return
		}

		// With ADMIN_PASSWORD set, admin requests carry the password. Only
		// the routes in adminPasswordExempt do not, so a newly added admin
		// route is protected by default.
		if h.cfg.AdminPassword != "" && !adminPasswordExempt[c.FullPath()] &&
			!adminPasswordMatches(c.GetHeader(AdminPasswordHeader), h.cfg.AdminPassword) {
			c.JSON(http.StatusForbidden, gin.H{
				"error":             "Admin password required",
				"password_required": true,
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// AdminPasswordHeader carries ADMIN_PASSWORD on admin requests.
const AdminPasswordHeader = "X-Admin-Password"

// adminPasswordExempt lists the admin routes that work without the password.
// They still need an admin.
var adminPasswordExempt = map[string]bool{
	// The frontend needs these to show and check the password gate.
	"/api/v1/admin/password-required": true,
	"/api/v1/admin/verify-password":   true,
	// Highlighting is decoration, used outside the admin panel.
	"/api/v1/admin/games/:app_id/highlight": true,
}

// adminPasswordMatches compares in constant time. Hashing first makes the
// comparison independent of the length of either value.
func adminPasswordMatches(given, want string) bool {
	g := sha256.Sum256([]byte(given))
	w := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(g[:], w[:]) == 1
}

// VerifyAdminPasswordRequest represents the request body for POST /admin/verify-password
type VerifyAdminPasswordRequest struct {
	Password string `json:"password" binding:"required"`
}

// VerifyAdminPassword checks if the provided password matches the admin password
// POST /api/v1/admin/verify-password
func (h *SettingsHandler) VerifyAdminPassword(c *gin.Context) {
	// If no admin password is configured, always allow access
	if h.cfg.AdminPassword == "" {
		c.JSON(http.StatusOK, gin.H{
			"valid":             true,
			"password_required": false,
		})
		return
	}

	var req VerifyAdminPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Password is required",
		})
		return
	}

	if adminPasswordMatches(req.Password, h.cfg.AdminPassword) {
		log.Printf("Admin password verified successfully")
		c.JSON(http.StatusOK, gin.H{
			"valid":             true,
			"password_required": true,
		})
	} else {
		log.Printf("Invalid admin password attempt")
		c.JSON(http.StatusForbidden, gin.H{
			"valid":             false,
			"password_required": true,
			"error":             "Invalid password",
		})
	}
}

// CheckAdminPasswordRequired checks if an admin password is configured
// GET /api/v1/admin/password-required
func (h *SettingsHandler) CheckAdminPasswordRequired(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"password_required": h.cfg.AdminPassword != "",
	})
}

// DeleteAllVotesResponse represents the response for POST /admin/votes/delete-all
type DeleteAllVotesResponse struct {
	Message      string `json:"message"`
	VotesDeleted int64  `json:"votes_deleted"`
}

// DeleteAllVotes deletes all votes from the database
// POST /api/v1/admin/votes/delete-all
func (h *SettingsHandler) DeleteAllVotes(c *gin.Context) {
	votesDeleted, err := h.voteRepo.DeleteAll()
	if err != nil {
		log.Printf("Error deleting all votes: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to delete votes",
		})
		return
	}

	log.Printf("Admin deleted all votes - %d votes deleted", votesDeleted)

	// Broadcast votes reset to all connected clients
	h.wsHub.BroadcastVotesReset()

	c.JSON(http.StatusOK, DeleteAllVotesResponse{
		Message:      "Alle Votes wurden gelöscht",
		VotesDeleted: votesDeleted,
	})
}

// KickUserRequest represents the request body for POST /admin/users/:id/kick
type KickUserRequest struct {
	Reason string `json:"reason"`
}

// BanUserRequest represents the request body for POST /admin/users/:id/ban
type BanUserRequest struct {
	Reason string `json:"reason"`
}

// GetAllUsersForAdmin returns all users for admin management
// GET /api/v1/admin/users
func (h *SettingsHandler) GetAllUsersForAdmin(c *gin.Context) {
	users, err := h.userRepo.GetAllForAdmin()
	if err != nil {
		log.Printf("Error getting users for admin: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to get users",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"users": users,
	})
}

// GetAllBannedUsers returns all banned users
// GET /api/v1/admin/users/banned
func (h *SettingsHandler) GetAllBannedUsers(c *gin.Context) {
	users, err := h.userRepo.GetAllBannedUsers()
	if err != nil {
		log.Printf("Error getting banned users: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to get banned users",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"banned_users": users,
	})
}

// KickUser removes a user and all their data
// POST /api/v1/admin/users/:id/kick
func (h *SettingsHandler) KickUser(c *gin.Context) {
	claims, _ := middleware.GetClaims(c)

	userID := c.Param("id")

	// Get user to kick
	var id uint64
	if _, err := fmt.Sscanf(userID, "%d", &id); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid user ID"})
		return
	}

	user, err := h.userRepo.GetByID(id)
	if err != nil {
		log.Printf("Error getting user for kick: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get user"})
		return
	}
	if user == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	// Delete the user (cascade will handle votes and chat messages)
	if err := h.userRepo.DeleteByID(id); err != nil {
		log.Printf("Error kicking user %d: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to kick user"})
		return
	}

	log.Printf("Admin %s kicked user %s (%s)", claims.SteamID, user.Username, user.SteamID)

	// Broadcast user kicked to all connected clients
	h.wsHub.BroadcastUserKicked(user.ID, user.Username)

	c.JSON(http.StatusOK, gin.H{
		"message":  "Spieler wurde gekickt",
		"username": user.Username,
	})
}

// BanUser bans a user (removes them and prevents re-login)
// POST /api/v1/admin/users/:id/ban
func (h *SettingsHandler) BanUser(c *gin.Context) {
	claims, _ := middleware.GetClaims(c)

	userID := c.Param("id")

	var req BanUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		// Reason is optional
		req.Reason = ""
	}

	// Get user to ban
	var id uint64
	if _, err := fmt.Sscanf(userID, "%d", &id); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid user ID"})
		return
	}

	user, err := h.userRepo.GetByID(id)
	if err != nil {
		log.Printf("Error getting user for ban: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get user"})
		return
	}
	if user == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	// Prevent admin from banning themselves
	if user.SteamID == claims.SteamID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Du kannst dich nicht selbst bannen"})
		return
	}

	// Add to ban list
	if err := h.userRepo.BanUser(user.SteamID, user.Username, req.Reason, claims.SteamID); err != nil {
		log.Printf("Error banning user %d: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to ban user"})
		return
	}

	// Delete the user (cascade will handle votes and chat messages)
	if err := h.userRepo.DeleteByID(id); err != nil {
		log.Printf("Error deleting banned user %d: %v", id, err)
		// Don't return error - user is already banned
	}

	log.Printf("Admin %s banned user %s (%s) - Reason: %s", claims.SteamID, user.Username, user.SteamID, req.Reason)

	// Broadcast user banned to all connected clients
	h.wsHub.BroadcastUserBanned(user.ID, user.Username)

	c.JSON(http.StatusOK, gin.H{
		"message":  "Spieler wurde gebannt",
		"username": user.Username,
	})
}

// UnbanUser removes a user from the ban list
// POST /api/v1/admin/users/unban/:steam_id
func (h *SettingsHandler) UnbanUser(c *gin.Context) {
	claims, _ := middleware.GetClaims(c)

	steamID := c.Param("steam_id")

	// Check if user is actually banned
	banned, err := h.userRepo.GetBannedUser(steamID)
	if err != nil {
		log.Printf("Error getting banned user: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get ban info"})
		return
	}
	if banned == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User is not banned"})
		return
	}

	// Remove from ban list
	if err := h.userRepo.UnbanUser(steamID); err != nil {
		log.Printf("Error unbanning user %s: %v", steamID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to unban user"})
		return
	}

	log.Printf("Admin %s unbanned user %s (%s)", claims.SteamID, banned.Username, steamID)

	c.JSON(http.StatusOK, gin.H{
		"message":  "Spieler wurde entbannt",
		"username": banned.Username,
	})
}
