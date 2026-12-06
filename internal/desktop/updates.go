package desktop

import (
	"context"
	"time"

	"whatsup/internal/updatecheck"
)

type updateAttempt struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// cancelUpdateLocked revokes the current network permission synchronously.
func (s *Service) cancelUpdateLocked() {
	if s.updateAttempt != nil {
		s.updateAttempt.cancel()
		s.updateAttempt = nil
	}
}

// CheckForUpdate is called by the native scheduler. It reserves a durable
// attempt and a revocable context under the current preferences and storage
// state, then releases both locks before making the request.
func CheckForUpdate(s *Service, parent context.Context, now time.Time, latest func(context.Context) (updatecheck.Version, error)) bool {
	s.mu.Lock()
	state := s.preferenceState
	online := s.state == "unlocked"
	s.mu.Unlock()
	if state == nil || !online || parent.Err() != nil {
		return false
	}
	attempt := s.reserveUpdate(state, parent, now)
	if attempt == nil {
		return false
	}
	var version updatecheck.Version
	err := attempt.ctx.Err()
	if err == nil {
		version, err = latest(attempt.ctx)
	}
	s.finishUpdate(state, attempt, version, err)
	return true
}

func (s *Service) reserveUpdate(state *appPreferenceState, parent context.Context, now time.Time) *updateAttempt {
	state.mutation.Lock()
	defer state.mutation.Unlock()
	state.mu.Lock()
	if state.closed || !state.updateEnabled || !state.updateReceipt.Due(now) || now.Before(state.updateRetryAt) {
		state.mu.Unlock()
		return nil
	}
	saved, err := state.loadLocked()
	if err != nil {
		// An inaccessible credential provider must not be asked every tick.
		state.updateRetryAt = now.Add(updatecheck.RetryInterval)
	}
	state.mu.Unlock()
	if err != nil || !saved.Values.UpdateCheck || !saved.UpdateReceipt.Due(now) {
		return nil
	}
	s.mu.Lock()
	quiesced := s.security != nil && s.security.operation != nil && s.security.operation.quiesced
	if s.state != "unlocked" || quiesced || s.preferenceState != state || s.updateAttempt != nil || parent.Err() != nil {
		s.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	attempt := &updateAttempt{ctx: ctx, cancel: cancel}
	s.updateAttempt = attempt
	s.mu.Unlock()

	saved.UpdateReceipt.AttemptedAt = now.UnixMilli()
	saved.UpdateReceipt.Pending = true
	if state.save(saved) != nil {
		state.mu.Lock()
		state.updateRetryAt = now.Add(updatecheck.RetryInterval)
		state.mu.Unlock()
		s.mu.Lock()
		if s.updateAttempt == attempt {
			s.cancelUpdateLocked()
		}
		s.mu.Unlock()
		return nil
	}
	return attempt
}

func (s *Service) finishUpdate(state *appPreferenceState, attempt *updateAttempt, version updatecheck.Version, checkErr error) {
	state.mutation.Lock()
	defer state.mutation.Unlock()
	s.mu.Lock()
	if s.updateAttempt != attempt {
		s.mu.Unlock()
		return
	}
	cancelled := attempt.ctx.Err() != nil
	s.cancelUpdateLocked()
	s.mu.Unlock()
	if cancelled {
		return
	}
	saved, err := state.store.Load()
	if err != nil {
		return
	}
	receipt := &saved.UpdateReceipt
	receipt.Pending = false
	if checkErr != nil {
		receipt.Result.Failed = true
	} else {
		receipt.Result = updatecheck.State{Checked: true, Latest: version.String()}
	}
	// If saving the result fails, the reservation still backs off the next
	// attempt. A store that can no longer authenticate fails closed.
	_ = state.save(saved)
}

// UpdateNotice is a local read. It never opens a retired preference store or
// starts a network request.
func UpdateNotice(s *Service) updatecheck.State {
	if s == nil {
		return updatecheck.State{}
	}
	s.mu.Lock()
	state := s.preferenceState
	s.mu.Unlock()
	if state == nil {
		return updatecheck.State{}
	}
	state.mutation.Lock()
	defer state.mutation.Unlock()
	if state.closed {
		return updatecheck.State{}
	}
	saved, err := state.store.Load()
	if err != nil || !saved.Values.UpdateCheck {
		return updatecheck.State{}
	}
	receipt := saved.UpdateReceipt
	s.mu.Lock()
	interrupted := receipt.Pending && s.updateAttempt == nil
	s.mu.Unlock()
	result := receipt.Result
	result.Failed = result.Failed || interrupted
	latest, _ := updatecheck.ParseVersion(result.Latest)
	current, _ := updatecheck.ParseVersion(Version)
	if !latest.Newer(current) {
		result.Latest = ""
	}
	return result
}
