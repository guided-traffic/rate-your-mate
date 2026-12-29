package services

import (
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
)

// CreditService handles credit calculation and management
type CreditService struct {
	cfg      *config.Config
	userRepo *repository.UserRepository
}

// NewCreditService creates a new credit service
func NewCreditService(cfg *config.Config, userRepo *repository.UserRepository) *CreditService {
	return &CreditService{
		cfg:      cfg,
		userRepo: userRepo,
	}
}

// CalculateAndUpdateCredits calculates new credits based on time elapsed and updates the user
// Returns the updated credit count
// Note: No new credits are generated while voting is paused, and time outside
// the voting window does not count
func (s *CreditService) CalculateAndUpdateCredits(user *models.User) (int, error) {
	rt := s.cfg.Runtime()

	// If voting is paused, don't generate new credits
	if rt.VotingPaused {
		return user.Credits, nil
	}

	now := time.Now()

	// Calculate time elapsed since last credit was given, inside the voting window
	countFrom := creditClockStart(rt, user)
	countTo := now
	if rt.HasVotingWindow() && countTo.After(rt.VotingEnd) {
		countTo = rt.VotingEnd
	}
	elapsed := countTo.Sub(countFrom)
	intervalDuration := time.Duration(rt.CreditIntervalMinutes) * time.Minute

	// Calculate how many new credits should be added
	newCredits := int(elapsed / intervalDuration)

	if newCredits <= 0 {
		// No new credits earned yet
		return user.Credits, nil
	}

	// Calculate total credits (capped at max)
	totalCredits := user.Credits + newCredits
	if totalCredits > rt.CreditMax {
		totalCredits = rt.CreditMax
	}

	// Calculate new last_credit_at time
	// We move it forward by the number of intervals used
	creditsActuallyAdded := totalCredits - user.Credits
	if creditsActuallyAdded > 0 || totalCredits == rt.CreditMax {
		// Move last_credit_at forward
		newLastCreditAt := countFrom.Add(time.Duration(newCredits) * intervalDuration)

		// Don't set it to the future
		if newLastCreditAt.After(now) {
			newLastCreditAt = now
		}

		// Update in database
		if err := s.userRepo.UpdateCredits(user.ID, totalCredits, newLastCreditAt); err != nil {
			return user.Credits, err
		}

		user.Credits = totalCredits
		user.LastCreditAt = newLastCreditAt
	}

	return totalCredits, nil
}

// creditClockStart returns when the interval towards the user's next credit
// began: at their last credit, but not before the voting window opened.
func creditClockStart(rt config.RuntimeSettings, user *models.User) time.Time {
	if rt.HasVotingWindow() && user.LastCreditAt.Before(rt.VotingStart) {
		return rt.VotingStart
	}
	return user.LastCreditAt
}

// GetTimeUntilNextCredit returns the duration until the user earns their next credit
// Returns 0 if the user is at max credits
// Returns -1 if voting is paused or the voting window is over (credit generation is disabled)
func (s *CreditService) GetTimeUntilNextCredit(user *models.User) time.Duration {
	rt := s.cfg.Runtime()

	// If voting is paused, credit generation is disabled
	if rt.VotingPaused || (rt.HasVotingWindow() && !time.Now().Before(rt.VotingEnd)) {
		return -1
	}

	if user.Credits >= rt.CreditMax {
		return 0
	}

	intervalDuration := time.Duration(rt.CreditIntervalMinutes) * time.Minute
	nextCreditAt := creditClockStart(rt, user).Add(intervalDuration)

	remaining := time.Until(nextCreditAt)
	if remaining < 0 {
		return 0
	}

	return remaining
}

// CanAffordVote checks if a user has enough credits to vote
func (s *CreditService) CanAffordVote(user *models.User) bool {
	return user.Credits >= 1
}

// VoteCost returns the credits a vote costs: one per point for a positive
// vote, NegativeVoteCost per point for a negative one.
func (s *CreditService) VoteCost(isPositive bool, points int) int {
	if isPositive {
		return points
	}
	return points * s.cfg.NegativeVoteCost
}

// CanAffordCost checks if a user has at least cost credits
func (s *CreditService) CanAffordCost(user *models.User, cost int) bool {
	return user.Credits >= cost
}

// DeductVoteCost deducts the cost of a vote from the user's credits
func (s *CreditService) DeductVoteCost(userID uint64) error {
	return s.userRepo.DeductCredit(userID)
}

// DeductCost deducts cost credits from the user
func (s *CreditService) DeductCost(userID uint64, cost int) error {
	return s.userRepo.DeductCredits(userID, cost)
}
