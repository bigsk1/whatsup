package desktop

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"whatsup/internal/preferences"
	"whatsup/internal/updatecheck"
)

func enableUpdateChecks(t *testing.T, s *Service) {
	t.Helper()
	values := preferences.Defaults()
	values.UpdateCheck = true
	if _, err := s.SetAppPreferences(values); err != nil {
		t.Fatal(err)
	}
}

func goOnlineForUpdates(t *testing.T, s *Service) {
	t.Helper()
	if status, err := s.UnlockStorage(); err != nil || status.StorageState != "unlocked" {
		t.Fatalf("go online: %+v, %v", status, err)
	}
}

func TestUpdateScheduleSurvivesRestart(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		wait time.Duration
	}{
		{"success", nil, updatecheck.Interval},
		{"failure", updatecheck.ErrUnavailable, updatecheck.RetryInterval},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, keys := configuredPreferences(t, AppPreferenceRuntimeOptions{})
			now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
			ctx := context.Background()
			calls := 0
			latest := func(context.Context) (updatecheck.Version, error) {
				calls++
				return updatecheck.Version{Major: 999}, test.err
			}
			goOnlineForUpdates(t, s)
			CheckForUpdate(s, ctx, now, latest)
			if calls != 0 {
				t.Fatal("requested an update before opting in")
			}
			s.LockStorage()
			enableUpdateChecks(t, s)
			CheckForUpdate(s, ctx, now, latest)
			if calls != 0 {
				t.Fatal("requested an update while offline")
			}
			goOnlineForUpdates(t, s)
			CheckForUpdate(s, ctx, now, latest)
			if calls != 1 {
				t.Fatalf("made %d requests, want 1", calls)
			}
			want := UpdateNotice(s)
			if test.err == nil && want != (updatecheck.State{Checked: true, Latest: "999.0.0"}) ||
				test.err != nil && want != (updatecheck.State{Failed: true}) {
				t.Fatalf("incorrect result: %+v", want)
			}
			if err := s.ServiceShutdown(); err != nil {
				t.Fatal(err)
			}
			reopened := New(s.directory, keys)
			if err := ConfigureAppPreferences(reopened, AppPreferenceRuntimeOptions{}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reopened.ServiceShutdown() })
			goOnlineForUpdates(t, reopened)
			if got := UpdateNotice(reopened); got != want {
				t.Fatalf("after restart: %+v, want %+v", got, want)
			}
			reads := keys.getCalls.Load()
			for _, elapsed := range []time.Duration{0, time.Minute, test.wait - time.Millisecond} {
				CheckForUpdate(reopened, ctx, now.Add(elapsed), latest)
			}
			if calls != 1 || keys.getCalls.Load() != reads {
				t.Fatalf("restart reset the limit: %d requests, %d extra credential reads", calls, keys.getCalls.Load()-reads)
			}
			current, ok := updatecheck.ParseVersion(Version)
			if !ok {
				t.Fatal("application version is not a plain release version")
			}
			CheckForUpdate(reopened, ctx, now.Add(test.wait), func(context.Context) (updatecheck.Version, error) {
				calls++
				return current, nil
			})
			if calls != 2 || UpdateNotice(reopened) != (updatecheck.State{Checked: true}) {
				t.Fatalf("the next check was not applied: %d requests, %+v", calls, UpdateNotice(reopened))
			}
		})
	}
}

func TestUpdateWorkerSkipsCredentialReadsWhileOffOrWaiting(t *testing.T) {
	s, keys := configuredPreferences(t, AppPreferenceRuntimeOptions{})
	goOnlineForUpdates(t, s)
	start := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	requests := 0
	check := func(now time.Time) {
		CheckForUpdate(s, context.Background(), now, func(context.Context) (updatecheck.Version, error) {
			requests++
			return updatecheck.Version{Major: 999}, nil
		})
	}
	assertIdle := func(now time.Time, wantRequests int) {
		t.Helper()
		reads := keys.getCalls.Load()
		for i := range 10 {
			check(now.Add(time.Duration(i) * time.Minute))
		}
		if extra := keys.getCalls.Load() - reads; extra != 0 || requests != wantRequests {
			t.Fatalf("idle scheduler made %d credential reads and %d total requests", extra, requests)
		}
	}
	assertIdle(start, 0)
	enableUpdateChecks(t, s)
	check(start)
	assertIdle(start.Add(time.Minute), 1)

	// A due check must authenticate again. Failure should back off reads, even
	// with an authenticated opt-in previously saved in memory.
	keys.mu.Lock()
	keys.fail = true
	keys.mu.Unlock()
	due := start.Add(updatecheck.Interval)
	reads := keys.getCalls.Load()
	check(due)
	if keys.getCalls.Load() != reads+1 || requests != 1 {
		t.Fatalf("a failed credential read should block the due request: %d reads, %d requests", keys.getCalls.Load()-reads, requests)
	}
	assertIdle(due.Add(time.Minute), 1)
	keys.mu.Lock()
	keys.fail = false
	keys.mu.Unlock()
	check(due.Add(updatecheck.RetryInterval))
	assertIdle(due.Add(updatecheck.RetryInterval+time.Minute), 2)
	if _, err := s.SetAppPreferences(preferences.Defaults()); err != nil {
		t.Fatal(err)
	}
	assertIdle(due.Add(2*updatecheck.Interval), 2)
}

func TestUpdateScheduleRecoversFromFutureAttempt(t *testing.T) {
	s, _ := configuredPreferences(t, AppPreferenceRuntimeOptions{})
	enableUpdateChecks(t, s)
	goOnlineForUpdates(t, s)
	now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	requests := 0
	latest := func(context.Context) (updatecheck.Version, error) {
		requests++
		return updatecheck.Version{Major: 999}, nil
	}
	CheckForUpdate(s, context.Background(), now.Add(48*time.Hour), latest)
	CheckForUpdate(s, context.Background(), now, latest)
	CheckForUpdate(s, context.Background(), now.Add(time.Minute), latest)
	if requests != 2 {
		t.Fatalf("correcting a future clock should allow one new check, got %d total", requests)
	}
}

func TestUpdateRequestIsRevokedAtTheStateTransition(t *testing.T) {
	for _, change := range []string{"offline and back", "opt out and back", "quiesce for recovery", "retire preferences"} {
		t.Run(change, func(t *testing.T) {
			s, keys := configuredPreferences(t, AppPreferenceRuntimeOptions{})
			enableUpdateChecks(t, s)
			goOnlineForUpdates(t, s)
			now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
			started := make(chan context.Context, 1)
			release := make(chan struct{})
			done := make(chan struct{})
			defer close(release)
			go func() {
				defer close(done)
				CheckForUpdate(s, context.Background(), now, func(ctx context.Context) (updatecheck.Version, error) {
					started <- ctx
					<-release
					return updatecheck.Version{Major: 999}, nil
				})
			}()
			var work context.Context
			select {
			case work = <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("request did not start")
			}
			switch change {
			case "offline and back":
				s.LockStorage()
				goOnlineForUpdates(t, s)
			case "opt out and back":
				if _, err := s.SetAppPreferences(preferences.Defaults()); err != nil {
					t.Fatal(err)
				}
				if got := UpdateNotice(s); got != (updatecheck.State{}) {
					t.Fatalf("opt-out left a notice: %+v", got)
				}
				enableUpdateChecks(t, s)
			case "quiesce for recovery":
				s.mu.Lock()
				op, err := s.beginSecurityLocked(true)
				if err == nil {
					err = s.quiesceSecurityLocked(op, true)
					s.finishSecurityLocked(op)
				}
				s.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			case "retire preferences":
				if err := CloseAppPreferences(s); err != nil {
					t.Fatal(err)
				}
				keys.mu.Lock()
				keys.fail = true
				keys.mu.Unlock()
				if err := ReopenAppPreferences(s); err == nil {
					t.Fatal("the simulated reopen unexpectedly succeeded")
				}
			}
			if work.Err() != context.Canceled {
				t.Fatal("the transition left the request authorized")
			}
			release <- struct{}{}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the check did not return")
			}
			wantFailed := change == "offline and back" || change == "quiesce for recovery"
			if got := UpdateNotice(s); got.Latest != "" || got.Checked || got.Failed != wantFailed {
				t.Fatalf("the revoked request published its answer: %+v", got)
			}
			if change == "offline and back" {
				if err := s.ServiceShutdown(); err != nil {
					t.Fatal(err)
				}
				s = New(s.directory, keys)
				t.Cleanup(func() { _ = s.ServiceShutdown() })
				if err := ConfigureAppPreferences(s, AppPreferenceRuntimeOptions{}); err != nil {
					t.Fatal(err)
				}
				goOnlineForUpdates(t, s)
			}
			if change != "opt out and back" {
				CheckForUpdate(s, context.Background(), now.Add(time.Minute), func(context.Context) (updatecheck.Version, error) {
					t.Fatal("an interrupted attempt or retired consent allowed another request")
					return updatecheck.Version{}, nil
				})
			}
		})
	}
}

type updateTestKeys struct {
	*preferenceTestKeys
	reads   atomic.Int32
	writing chan struct{}
	resume  chan struct{}
}

func (k *updateTestKeys) Get() (string, error) {
	// Once armed, the first read loads consent and the second is Save's first
	// read. At that point the request has a context but cannot dispatch yet.
	if k.reads.Add(1) == 2 {
		close(k.writing)
		<-k.resume
	}
	return k.preferenceTestKeys.Get()
}

func TestUpdateCheckGoingOfflineBeforeDispatch(t *testing.T) {
	keys := &updateTestKeys{
		preferenceTestKeys: &preferenceTestKeys{value: base64.RawStdEncoding.EncodeToString(make([]byte, 32))},
		writing:            make(chan struct{}),
		resume:             make(chan struct{}),
	}
	keys.reads.Store(1000)
	s := New(filepath.Join(t.TempDir(), "private"), keys)
	if err := ConfigureAppPreferences(s, AppPreferenceRuntimeOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.ServiceShutdown() })
	enableUpdateChecks(t, s)
	goOnlineForUpdates(t, s)
	keys.reads.Store(0)
	var requests atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		CheckForUpdate(s, context.Background(), time.Now(), func(context.Context) (updatecheck.Version, error) {
			requests.Add(1)
			return updatecheck.Version{Major: 999}, nil
		})
	}()
	select {
	case <-keys.writing:
	case <-time.After(5 * time.Second):
		close(keys.resume)
		t.Fatal("the pending reservation did not reach the write")
	}
	s.LockStorage()
	close(keys.resume)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the check did not return")
	}
	if requests.Load() != 0 {
		t.Fatal("the update request was dispatched after going offline")
	}
}
