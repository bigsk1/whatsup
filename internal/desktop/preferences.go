package desktop

import (
	"errors"
	"sync"
	"time"

	"whatsup/internal/preferences"
	"whatsup/internal/transport"
	"whatsup/internal/updatecheck"
)

type AppPreferences = preferences.Values

type AppPreferenceRuntimeOptions struct {
	SetStartAtLogin func(bool) error
	OnChanged       func(AppPreferences)
}

type appPreferenceState struct {
	mu       sync.Mutex
	mutation sync.Mutex
	store    *preferences.Store
	options  AppPreferenceRuntimeOptions
	closed   bool
	// These hints only skip work. A due check still reads authenticated preferences.
	updateEnabled bool
	updateReceipt updatecheck.Receipt
	updateRetryAt time.Time
}

func (state *appPreferenceState) rememberUpdateSchedule(snapshot preferences.Snapshot) {
	state.updateEnabled = snapshot.Values.UpdateCheck
	state.updateReceipt = snapshot.UpdateReceipt
	state.updateRetryAt = time.Time{}
}

// loadLocked refreshes the schedule from a successful read. The caller holds
// state.mu, or has not published the preference state yet.
func (state *appPreferenceState) loadLocked() (preferences.Snapshot, error) {
	snapshot, err := state.store.Load()
	if err == nil {
		state.rememberUpdateSchedule(snapshot)
	}
	return snapshot, err
}

func (state *appPreferenceState) save(snapshot preferences.Snapshot) error {
	state.mu.Lock()
	defer state.mu.Unlock()
	if err := state.store.Save(snapshot); err != nil {
		return err
	}
	state.rememberUpdateSchedule(snapshot)
	return nil
}

func ConfigureAppPreferences(s *Service, options AppPreferenceRuntimeOptions) error {
	if s == nil {
		return errors.New("App preferences are unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.preferenceState != nil {
		return errors.New("App preferences are already configured")
	}
	s.preferenceOptions = options
	store, err := preferences.Open(s.directory, s.keys)
	if err != nil {
		return errors.New("App preferences could not be authenticated")
	}
	s.preferenceState = &appPreferenceState{store: store, options: options}
	// Calls and update checks stay off unless authenticated preferences allow them.
	if loaded, err := s.preferenceState.loadLocked(); err == nil {
		s.calls.setSettings(loaded.Values)
	} else {
		s.calls.setSettings(AppPreferences{})
	}
	return nil
}

func (s *Service) appPreferences() (*appPreferenceState, error) {
	if s == nil {
		return nil, errors.New("App preferences are unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.preferenceState == nil {
		store, err := preferences.Open(s.directory, s.keys)
		if err != nil {
			return nil, errors.New("App preferences could not be authenticated")
		}
		s.preferenceState = &appPreferenceState{store: store, options: s.preferenceOptions}
		if loaded, err := s.preferenceState.loadLocked(); err == nil {
			s.calls.setSettings(loaded.Values)
		}
	}
	return s.preferenceState, nil
}

// An unreadable preference must never turn relay fallback on.
func (s *Service) deliveryPolicyLocked() transport.Policy {
	if state := s.preferenceState; state != nil {
		state.mu.Lock()
		defer state.mu.Unlock()
		if state.closed {
			return transport.DirectOnly
		}
		loaded, err := state.loadLocked()
		if err != nil || loaded.Values.DirectTrafficOnly {
			return transport.DirectOnly
		}
		return transport.RelayFallback
	}
	// A component may open local storage without a configured preference
	// controller. Read the persisted policy without retaining a writer.
	store, err := preferences.Open(s.directory, s.keys)
	if err != nil {
		return transport.DirectOnly
	}
	defer store.Close()
	loaded, err := store.Load()
	if err != nil || loaded.Values.DirectTrafficOnly {
		return transport.DirectOnly
	}
	return transport.RelayFallback
}

func (s *Service) GetAppPreferences() (AppPreferences, error) {
	state, err := s.appPreferences()
	if err != nil {
		return AppPreferences{}, err
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.closed {
		return AppPreferences{}, errors.New("App preferences are unavailable")
	}
	loaded, err := state.loadLocked()
	if err != nil {
		return AppPreferences{}, errors.New("App preferences could not be authenticated")
	}
	return loaded.Values, nil
}

// WithAppPreferences leases current opt-ins through one bounded backend action.
// It runs outside Service.mu; the callback may take that lock, but must not
// mutate preferences or close the preference controller from inside the lease.
// Once SetAppPreferences returns, no earlier lease can still deliver content.
func WithAppPreferences(s *Service, use func(AppPreferences) error) error {
	if use == nil {
		return errors.New("App preferences are unavailable")
	}
	state, err := s.appPreferences()
	if err != nil {
		return err
	}
	state.mutation.Lock()
	defer state.mutation.Unlock()
	state.mu.Lock()
	closed := state.closed
	state.mu.Unlock()
	if closed {
		return errors.New("App preferences are unavailable")
	}
	value, err := state.store.Load()
	if err != nil {
		return errors.New("App preferences could not be authenticated")
	}
	return use(value.Values)
}

func (s *Service) SetAppPreferences(values AppPreferences) (AppPreferences, error) {
	state, err := s.appPreferences()
	if err != nil {
		return AppPreferences{}, err
	}
	state.mutation.Lock()
	defer state.mutation.Unlock()
	state.mu.Lock()
	if state.closed {
		state.mu.Unlock()
		return AppPreferences{}, errors.New("App preferences are unavailable")
	}
	old, err := state.loadLocked()
	state.mu.Unlock()
	if err != nil {
		return AppPreferences{}, errors.New("App preferences could not be authenticated")
	}
	if values == old.Values {
		return old.Values, nil
	}
	changedStartup := old.Values.StartAtLogin != values.StartAtLogin
	if changedStartup {
		if state.options.SetStartAtLogin == nil || state.options.SetStartAtLogin(values.StartAtLogin) != nil {
			return old.Values, errors.New("Start at login could not be changed")
		}
	}
	next := old
	next.Values = values
	if !values.UpdateCheck {
		next.UpdateReceipt = updatecheck.Receipt{}
	}
	if old.Values.UpdateCheck && !values.UpdateCheck {
		s.mu.Lock()
		s.cancelUpdateLocked()
		s.mu.Unlock()
	}
	if err := s.saveAppPreferences(state, old, next); err != nil {
		if changedStartup && state.options.SetStartAtLogin(old.Values.StartAtLogin) != nil {
			return old.Values, errors.New("App preferences could not be saved or startup restored. Review your operating system startup setting")
		}
		return old.Values, errors.New("App preferences could not be saved")
	}
	if state.options.OnChanged != nil {
		state.options.OnChanged(values)
	}
	// A call setting takes effect at once, including on a call in progress.
	if old.Values.VoiceCalls != values.VoiceCalls || old.Values.VideoCalls != values.VideoCalls {
		s.applyCallSettings(values)
	}
	return values, nil
}

func (s *Service) saveAppPreferences(state *appPreferenceState, old, next preferences.Snapshot) error {
	if old.Values.DirectTrafficOnly == next.Values.DirectTrafficOnly {
		return state.save(next)
	}
	s.mu.Lock()
	wasUnlocked := s.state == "unlocked"
	defer s.finishStorageCall(wasUnlocked)
	if s.security != nil && s.security.operation != nil {
		return errors.New("A local security operation is in progress")
	}
	// Retire both invitation and contact transports before the setting changes.
	// Their queues can contain already encrypted packets from the prior mode.
	if wasUnlocked && s.lockStorageLocked().StorageState != "locked" {
		return errors.New("Local storage could not be locked")
	}
	return state.save(next)
}

func TrayNoticeSeen(s *Service) (bool, error) {
	state, err := s.appPreferences()
	if err != nil {
		return false, err
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.closed {
		return false, errors.New("App preferences are unavailable")
	}
	value, err := state.store.Load()
	if err != nil {
		return false, errors.New("App preferences could not be authenticated")
	}
	return value.TrayNoticeSeen, nil
}

func MarkTrayNoticeSeen(s *Service) error {
	state, err := s.appPreferences()
	if err != nil {
		return err
	}
	state.mutation.Lock()
	defer state.mutation.Unlock()
	state.mu.Lock()
	closed := state.closed
	state.mu.Unlock()
	if closed {
		return errors.New("App preferences are unavailable")
	}
	value, err := state.store.Load()
	if err != nil {
		return errors.New("App preferences could not be authenticated")
	}
	if value.TrayNoticeSeen {
		return nil
	}
	value.TrayNoticeSeen = true
	if state.store.Save(value) != nil {
		return errors.New("The tray notice could not be saved")
	}
	return nil
}

func CloseAppPreferences(s *Service) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	state := s.preferenceState
	if state == nil {
		s.preferenceState = &appPreferenceState{closed: true}
	}
	s.mu.Unlock()
	if state == nil {
		return nil
	}
	state.mutation.Lock()
	defer state.mutation.Unlock()
	s.mu.Lock()
	if s.preferenceState == state {
		s.cancelUpdateLocked()
	}
	state.mu.Lock()
	state.closed = true
	state.mu.Unlock()
	s.mu.Unlock()
	if state.store != nil && state.store.Close() != nil {
		return errors.New("App preferences could not be closed")
	}
	return nil
}

// ReopenAppPreferences is Go-only recovery integration. It retains native
// callbacks and is never an ordinary unlock fallback for unreadable preferences.
func ReopenAppPreferences(s *Service) error {
	if s == nil {
		return errors.New("App preferences are unavailable")
	}
	if err := CloseAppPreferences(s); err != nil {
		return err
	}
	s.mu.Lock()
	options := s.preferenceOptions
	s.preferenceState = nil
	s.mu.Unlock()
	return ConfigureAppPreferences(s, options)
}
