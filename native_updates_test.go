package main

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"whatsup/internal/desktop"
	"whatsup/internal/preferences"
	"whatsup/internal/updatecheck"
)

type updatePreferenceKeys struct{}

func (updatePreferenceKeys) Get() (string, error) {
	return base64.RawStdEncoding.EncodeToString(make([]byte, 32)), nil
}

func (updatePreferenceKeys) Set(string) error { return nil }

func TestNativeUpdateWorkerPublishesTheDurableResult(t *testing.T) {
	h := newNativeTasks(nil)
	h.backend = desktop.New(filepath.Join(t.TempDir(), "private"), updatePreferenceKeys{})
	defer h.backend.ServiceShutdown()
	defer h.stopTasks()
	notices := make(chan NativeUpdateNotice, 4)
	h.updateSink = func(notice NativeUpdateNotice) { notices <- notice }
	if err := desktop.ConfigureAppPreferences(h.backend, desktop.AppPreferenceRuntimeOptions{OnChanged: h.preferencesChanged}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.backend.UnlockStorage(); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	latest := func(context.Context) (updatecheck.Version, error) {
		requests.Add(1)
		return updatecheck.Version{Major: 999}, nil
	}
	h.startUpdates(latest)
	h.startUpdates(latest)
	bridge := &nativeLifecycle{host: h}
	if got := bridge.GetUpdateNotice(); got != (NativeUpdateNotice{}) || requests.Load() != 0 {
		t.Fatalf("the bridge started a check while off: %+v", got)
	}

	values := preferences.Defaults()
	values.UpdateCheck = true
	if _, err := h.backend.SetAppPreferences(values); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-notices:
		want := NativeUpdateNotice{Latest: "999.0.0", Checked: true}
		if got != want || bridge.GetUpdateNotice() != want || requests.Load() != 1 {
			t.Fatalf("update worker published %+v, bridge %+v, requests %d", got, bridge.GetUpdateNotice(), requests.Load())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the opted-in worker did not publish a notice")
	}

	if _, err := h.backend.SetAppPreferences(preferences.Defaults()); err != nil {
		t.Fatal(err)
	}
	if got := bridge.GetUpdateNotice(); got != (NativeUpdateNotice{}) {
		t.Fatalf("the bridge retained a notice after opt-out: %+v", got)
	}
}

func TestNativeUpdateWorkerWakesWhenGoingOnline(t *testing.T) {
	h := newNativeTasks(nil)
	h.backend = desktop.New(filepath.Join(t.TempDir(), "private"), updatePreferenceKeys{})
	defer h.backend.ServiceShutdown()
	defer h.stopTasks()
	if err := desktop.ConfigureRuntime(h.backend, desktop.RuntimeOptions{OnOnline: h.wakeUpdates}); err != nil {
		t.Fatal(err)
	}
	// Use a saved opt-in with no preference-change signal so going online is
	// the only event that can wake the worker before the fallback timer.
	if err := desktop.ConfigureAppPreferences(h.backend, desktop.AppPreferenceRuntimeOptions{}); err != nil {
		t.Fatal(err)
	}
	values := preferences.Defaults()
	values.UpdateCheck = true
	if _, err := h.backend.SetAppPreferences(values); err != nil {
		t.Fatal(err)
	}
	notices := make(chan NativeUpdateNotice, 2)
	h.updateSink = func(notice NativeUpdateNotice) { notices <- notice }
	h.startUpdates(func(context.Context) (updatecheck.Version, error) {
		return updatecheck.Version{Major: 999}, nil
	})
	if _, err := h.backend.UnlockStorage(); err != nil {
		t.Fatal(err)
	}
	select {
	case notice := <-notices:
		if notice != (NativeUpdateNotice{Latest: "999.0.0", Checked: true}) {
			t.Fatalf("going online published %+v", notice)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("going online did not wake the opted-in checker")
	}
}

func TestUpdateCheckBridgeIsInertWithoutAHost(t *testing.T) {
	var missing *nativeLifecycle
	for _, bridge := range []*nativeLifecycle{missing, {}, {host: &nativeHost{}}} {
		if bridge.GetUpdateNotice() != (NativeUpdateNotice{}) {
			t.Fatal("an unconfigured bridge reported an update")
		}
	}
	h := newNativeTasks(nil)
	defer h.stopTasks()
	h.startUpdates(updatecheck.Latest)
	h.preferencesChanged(desktop.AppPreferences{UpdateCheck: true})
	if _, ok := updatecheck.ParseVersion(desktop.Version); !ok {
		t.Fatal("the application version is not a plain release version")
	}
}
