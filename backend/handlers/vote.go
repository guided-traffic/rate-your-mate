package handlers

import (
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/middleware"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
	"github.com/guided-traffic/rate-your-mate/backend/services"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

// maxCommentLength is the longest vote comment, in characters.
const maxCommentLength = 160

// VoteHandler handles vote-related endpoints
type VoteHandler struct {
	voteRepo      *repository.VoteRepository
	userRepo      *repository.UserRepository
	creditService *services.CreditService
	wsHub         *websocket.Hub
	cfg           *config.Config
}

// NewVoteHandler creates a new vote handler
func NewVoteHandler(voteRepo *repository.VoteRepository, userRepo *repository.UserRepository, creditService *services.CreditService, wsHub *websocket.Hub, cfg *config.Config) *VoteHandler {
	return &VoteHandler{
		voteRepo:      voteRepo,
		userRepo:      userRepo,
		creditService: creditService,
		wsHub:         wsHub,
		cfg:           cfg,
	}
}

// Create creates a new vote
// POST /api/v1/votes
func (h *VoteHandler) Create(c *gin.Context) {
	rt := h.cfg.Runtime()

	// Check if voting is paused
	if rt.VotingPaused {
		c.JSON(http.StatusForbidden, gin.H{
			"error": "Voting is currently paused by admin",
		})
		return
	}
	if !rt.InVotingWindow(time.Now()) {
		c.JSON(http.StatusForbidden, gin.H{
			"error": "Voting is closed outside the voting time",
		})
		return
	}

	// Get current user
	fromUserID, ok := middleware.GetUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Not authenticated",
		})
		return
	}

	// Parse request body
	var req models.CreateVoteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid request body",
		})
		return
	}

	// Validate achievement early to check if negative voting is disabled
	if !models.IsValidAchievement(req.AchievementID) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid achievement ID",
		})
		return
	}

	// Check if negative voting is disabled
	achievement, _ := models.GetAchievement(req.AchievementID)
	if rt.NegativeVotingDisabled && !achievement.IsPositive {
		c.JSON(http.StatusForbidden, gin.H{
			"error": "Negative voting is currently disabled by admin",
		})
		return
	}

	// Default to 1 point if not specified
	points := req.Points
	if points == 0 {
		points = 1
	}

	// Validate points
	if points < 1 || points > config.MaxVotePoints {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("Points must be between 1 and %d", config.MaxVotePoints),
		})
		return
	}
	if !achievement.IsPositive && points > h.cfg.NegativeVoteMaxPoints {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("Negative votes can give at most %d point(s)", h.cfg.NegativeVoteMaxPoints),
		})
		return
	}

	// Can't vote for yourself
	if fromUserID == req.ToUserID {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Cannot vote for yourself",
		})
		return
	}

	// Check if target user exists
	toUser, err := h.userRepo.GetByID(req.ToUserID)
	if err != nil {
		log.Printf("Failed to check target user: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to process vote",
		})
		return
	}
	if toUser == nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Target user not found",
		})
		return
	}

	// Validate comment length (max 160 characters) before anything is charged
	var comment *string
	if req.Comment != nil && len(*req.Comment) > 0 {
		if utf8.RuneCountInString(*req.Comment) > maxCommentLength {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Comment must be at most 160 characters",
			})
			return
		}
		comment = req.Comment
	}

	// Check and update credits for current user
	fromUser, err := h.userRepo.GetByID(fromUserID)
	if err != nil {
		log.Printf("Failed to load current user: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to process vote",
		})
		return
	}
	if fromUser == nil {
		// The token outlived the account (kicked or banned).
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Account removed or banned",
		})
		return
	}

	// Calculate current credits
	_, err = h.creditService.CalculateAndUpdateCredits(fromUser)
	if err != nil {
		log.Printf("Failed to calculate credits: %v", err)
	}

	// Reload user to get updated credits
	if reloaded, err := h.userRepo.GetByID(fromUserID); err == nil && reloaded != nil {
		fromUser = reloaded
	}

	// Check if user has enough credits for the vote
	cost := h.creditService.VoteCost(achievement.IsPositive, points)
	if !h.creditService.CanAffordCost(fromUser, cost) {
		c.JSON(http.StatusPaymentRequired, gin.H{
			"error":   "Insufficient credits",
			"credits": fromUser.Credits,
		})
		return
	}

	if err := h.creditService.DeductCost(fromUserID, cost); err != nil {
		log.Printf("Failed to deduct credits: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to process vote",
		})
		return
	}

	// Get the current king before creating votes (only for positive achievements)
	var previousKingID uint64
	if achievement.IsPositive {
		champsBefore, _ := h.voteRepo.GetChampions()
		if champsBefore != nil && champsBefore.King != nil {
			previousKingID = champsBefore.King.User.ID
		}
	}

	// Determine if vote is secret:
	// - If is_secret is explicitly set in request, use that value
	// - Otherwise: negative achievements default to secret, positive to open
	isSecret := !achievement.IsPositive // default: negative=secret, positive=open
	if req.IsSecret != nil {
		isSecret = *req.IsSecret
	}

	// Create a single vote with points value
	vote := &models.Vote{
		FromUserID:    fromUserID,
		ToUserID:      req.ToUserID,
		AchievementID: req.AchievementID,
		Points:        points,
		IsSecret:      isSecret,
		Comment:       comment,
	}

	if err := h.voteRepo.Create(vote); err != nil {
		log.Printf("Failed to create vote: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to create vote",
		})
		return
	}

	// Get full vote details for response
	voteDetails, err := h.voteRepo.GetByID(vote.ID)
	if err != nil {
		log.Printf("Failed to get vote details: %v", err)
	}

	// Broadcast vote to all WebSocket clients (once, with points info)
	if voteDetails != nil && h.wsHub != nil {
		achievement, _ := models.GetAchievement(voteDetails.AchievementID)

		// Determine if sender should be anonymized based on visibility mode
		shouldAnonymize := false
		switch rt.VoteVisibilityMode {
		case "all_secret":
			shouldAnonymize = true
		case "all_public":
			shouldAnonymize = false
		default: // "user_choice"
			shouldAnonymize = isSecret
		}

		// Prepare payload - anonymize sender if needed
		fromUserID := voteDetails.FromUser.ID
		fromUsername := voteDetails.FromUser.Username
		fromAvatar := voteDetails.FromUser.AvatarSmall
		if shouldAnonymize {
			fromUserID = 0
			fromUsername = "Anonym"
			fromAvatar = ""
		}

		payload := &websocket.VotePayload{
			VoteID:        voteDetails.ID,
			FromUserID:    fromUserID,
			FromUsername:  fromUsername,
			FromAvatar:    fromAvatar,
			ToUserID:      voteDetails.ToUser.ID,
			ToUsername:    voteDetails.ToUser.Username,
			ToAvatar:      voteDetails.ToUser.AvatarSmall,
			AchievementID: voteDetails.AchievementID,
			Achievement:   achievement.Name,
			IsPositive:    achievement.IsPositive,
			IsSecret:      shouldAnonymize,
			CreatedAt:     voteDetails.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
			Points:        points,
		}

		// Broadcast to all clients - frontend decides who shows notification popup
		h.wsHub.BroadcastVote(payload)

		// Check if the king has changed (only for positive achievements)
		if achievement.IsPositive {
			champsAfter, _ := h.voteRepo.GetChampions()
			if champsAfter != nil && champsAfter.King != nil {
				newKingID := champsAfter.King.User.ID
				// If king changed, broadcast the new king notification
				if newKingID != previousKingID {
					h.wsHub.BroadcastNewKing(
						newKingID,
						champsAfter.King.User.Username,
						champsAfter.King.User.AvatarURL,
					)
				}
			}
		}
	}

	// Return updated credits
	if reloaded, err := h.userRepo.GetByID(fromUserID); err == nil && reloaded != nil {
		fromUser = reloaded
	}

	c.JSON(http.StatusCreated, gin.H{
		"vote":    voteDetails,
		"credits": fromUser.Credits,
	})
}

// GetTimeline returns recent votes for the timeline
// GET /api/v1/votes
func (h *VoteHandler) GetTimeline(c *gin.Context) {
	votes, err := h.voteRepo.GetRecent(100)
	if err != nil {
		log.Printf("Failed to get timeline: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to load timeline",
		})
		return
	}

	if votes == nil {
		votes = []models.VoteWithDetails{}
	}

	// Apply visibility mode to all votes
	visibilityMode := h.cfg.Runtime().VoteVisibilityMode
	for i := range votes {
		votes[i].ApplyVisibilityMode(visibilityMode)
	}

	c.JSON(http.StatusOK, gin.H{
		"votes": votes,
	})
}

// GetLeaderboard returns the leaderboard (top 3 per achievement)
// GET /api/v1/leaderboard
func (h *VoteHandler) GetLeaderboard(c *gin.Context) {
	leaderboard, err := h.voteRepo.GetLeaderboard(3)
	if err != nil {
		log.Printf("Failed to get leaderboard: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to load leaderboard",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"leaderboard": leaderboard,
	})
}

// GetChampions returns the king (winner) and brother of the king (loser)
// GET /api/v1/champions
func (h *VoteHandler) GetChampions(c *gin.Context) {
	champions, err := h.voteRepo.GetChampions()
	if err != nil {
		log.Printf("Failed to get champions: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to load champions",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"champions": champions,
	})
}

// GlobalRankingResponse represents the response for GET /api/v1/ranking
type GlobalRankingResponse struct {
	Rankings           []repository.PlayerRanking `json:"rankings"`
	TotalVotes         int                        `json:"total_votes"`
	MinVotesForRanking int                        `json:"min_votes_for_ranking"`
	RankingActive      bool                       `json:"ranking_active"`
}

// GetGlobalRanking returns the global ranking based on net votes
// GET /api/v1/ranking
func (h *VoteHandler) GetGlobalRanking(c *gin.Context) {
	rankings, err := h.voteRepo.GetGlobalRanking()
	if err != nil {
		log.Printf("Failed to get global ranking: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to load ranking",
		})
		return
	}

	totalVotes, err := h.voteRepo.GetTotalVoteCount()
	if err != nil {
		log.Printf("Failed to get total vote count: %v", err)
		totalVotes = 0
	}

	minVotes := h.cfg.Runtime().MinVotesForRanking
	c.JSON(http.StatusOK, GlobalRankingResponse{
		Rankings:           rankings,
		TotalVotes:         totalVotes,
		MinVotesForRanking: minVotes,
		RankingActive:      totalVotes >= minVotes,
	})
}

// GetMyRanking returns the current user's rank
// GET /api/v1/ranking/me
func (h *VoteHandler) GetMyRanking(c *gin.Context) {
	userID, ok := middleware.GetUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Not authenticated",
		})
		return
	}

	totalVotes, err := h.voteRepo.GetTotalVoteCount()
	if err != nil {
		log.Printf("Failed to get total vote count: %v", err)
		totalVotes = 0
	}

	minVotes := h.cfg.Runtime().MinVotesForRanking
	rankingActive := totalVotes >= minVotes

	// If ranking is not active yet, return early
	if !rankingActive {
		c.JSON(http.StatusOK, gin.H{
			"rank":                  nil,
			"total_votes":           totalVotes,
			"min_votes_for_ranking": minVotes,
			"ranking_active":        false,
		})
		return
	}

	ranking, err := h.voteRepo.GetUserRank(userID)
	if err != nil {
		log.Printf("Failed to get user rank: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to load ranking",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"rank":                  ranking,
		"total_votes":           totalVotes,
		"min_votes_for_ranking": minVotes,
		"ranking_active":        true,
	})
}

// ToggleInvalidation toggles the is_invalidated flag of a vote (admin only)
// PUT /api/v1/votes/:id/invalidate
func (h *VoteHandler) ToggleInvalidation(c *gin.Context) {
	// Get the vote ID from URL parameter
	voteIDStr := c.Param("id")
	voteID, err := strconv.ParseUint(voteIDStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid vote ID",
		})
		return
	}

	// Check if user is admin
	claims, ok := middleware.GetClaims(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Not authenticated",
		})
		return
	}

	if !h.cfg.IsAdmin(claims.SteamID) {
		c.JSON(http.StatusForbidden, gin.H{
			"error": "Admin access required",
		})
		return
	}

	// Check if vote exists
	vote, err := h.voteRepo.GetByID(voteID)
	if err != nil {
		log.Printf("Failed to get vote: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to get vote",
		})
		return
	}
	if vote == nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": "Vote not found",
		})
		return
	}

	// Toggle invalidation
	newState, err := h.voteRepo.ToggleInvalidation(voteID)
	if err != nil {
		log.Printf("Failed to toggle vote invalidation: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to toggle invalidation",
		})
		return
	}

	// Broadcast vote invalidation update via WebSocket
	if h.wsHub != nil {
		h.wsHub.BroadcastVoteInvalidation(voteID, newState)
	}

	c.JSON(http.StatusOK, gin.H{
		"vote_id":        voteID,
		"is_invalidated": newState,
	})
}
