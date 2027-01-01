package services

import (
	"log"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

// CountdownService handles countdown expiration and automatic voting pause lift
type CountdownService struct {
	cfg      *config.Config
	wsHub    *websocket.Hub
	userRepo *repository.UserRepository
	settings *SettingsStore
	ticker   *time.Ticker
	done     chan bool
}

// NewCountdownService creates a new countdown service
func NewCountdownService(cfg *config.Config, wsHub *websocket.Hub, userRepo *repository.UserRepository, settings *SettingsStore) *CountdownService {
	return &CountdownService{
		cfg:      cfg,
		wsHub:    wsHub,
		userRepo: userRepo,
		settings: settings,
		done:     make(chan bool),
	}
}

// Start begins the countdown watcher
func (s *CountdownService) Start() {
	// Check every second for countdown expiration
	s.ticker = time.NewTicker(1 * time.Second)
	go s.watch()
	log.Println("Countdown service started")
}

// Stop stops the countdown watcher
func (s *CountdownService) Stop() {
	if s.ticker != nil {
		s.ticker.Stop()
	}
	s.done <- true
	log.Println("Countdown service stopped")
}

// watch continuously checks if the countdown has expired
func (s *CountdownService) watch() {
	for {
		select {
		case <-s.done:
			return
		case <-s.ticker.C:
			s.checkCountdown()
		}
	}
}

// checkCountdown checks if the countdown has expired and lifts voting pause
func (s *CountdownService) checkCountdown() {
	// Skip if no countdown is set or it has not expired yet
	isExpired := func(r *config.RuntimeSettings) bool {
		return !r.CountdownTarget.IsZero() && time.Now().After(r.CountdownTarget)
	}
	if rt := s.cfg.Runtime(); !isExpired(&rt) {
		return
	}

	// Decide and update in one step so an admin change in between is not lost.
	var expired, unpaused bool
	var target, pausedAt time.Time
	rt, err := s.settings.Update(func(r *config.RuntimeSettings) {
		if !isExpired(r) {
			return
		}
		expired, target = true, r.CountdownTarget
		// Only a pause from before the target waits for this countdown. A
		// COUNTDOWN_TARGET in the past expires again on every start and must
		// not lift a pause that an admin set later.
		if r.VotingPaused && !r.VotingPausedAt.After(r.CountdownTarget) {
			unpaused, pausedAt = true, r.VotingPausedAt
			r.VotingPaused = false
			r.VotingPausedAt = time.Time{}
		}
		r.CountdownTarget = time.Time{}
	})
	if err != nil {
		log.Printf("Warning: Failed to store the end of the countdown, trying again: %v", err)
		return
	}
	if !expired {
		return
	}
	log.Printf("Countdown expired at %v (voting pause lifted: %v)", target, unpaused)

	if unpaused {
		// Shift credit timers if voting was paused
		if !pausedAt.IsZero() {
			pauseDuration := time.Since(pausedAt)
			log.Printf("Automatically resumed voting after %v pause (countdown expired)", pauseDuration)

			// Shift all users' last_credit_at forward by the pause duration
			if err := s.userRepo.ShiftAllLastCreditAt(pauseDuration); err != nil {
				log.Printf("Warning: Failed to shift last_credit_at times: %v", err)
			} else {
				log.Printf("Shifted all users' last_credit_at forward by %v", pauseDuration)
			}
		}

		// Broadcast settings update
		votingStart, votingEnd := rt.FormatVotingWindow()
		s.wsHub.BroadcastSettingsUpdate(&websocket.SettingsPayload{
			CreditIntervalMinutes:  rt.CreditIntervalMinutes,
			CreditMax:              rt.CreditMax,
			VotingPaused:           rt.VotingPaused,
			VotingStart:            votingStart,
			VotingEnd:              votingEnd,
			VoteVisibilityMode:     rt.VoteVisibilityMode,
			NegativeVotingDisabled: rt.NegativeVotingDisabled,
			CountdownTarget:        nil, // Countdown has expired
		})
	}

	log.Println("Countdown target cleared")
}
