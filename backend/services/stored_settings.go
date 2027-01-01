package services

import (
	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
)

// RestoreSettings applies the admin settings stored in the database to the
// runtime settings. It has to run before anything reads or changes them.
func RestoreSettings(cfg *config.Config, repo *repository.SettingsRepository) error {
	votingStart, votingEnd, err := repo.GetVotingWindow()
	if err != nil {
		return err
	}
	pausedAt, err := repo.GetVotingPausedAt()
	if err != nil {
		return err
	}
	mode, err := repo.GetVoteVisibilityMode()
	if err != nil {
		return err
	}

	cfg.UpdateRuntime(func(r *config.RuntimeSettings) {
		r.VotingStart, r.VotingEnd = votingStart, votingEnd
		if !pausedAt.IsZero() {
			r.VotingPaused, r.VotingPausedAt = true, pausedAt
		}
		if mode != "" {
			r.VoteVisibilityMode = mode
		}
	})
	return nil
}
