package main

import (
	"context"
	"time"

	"whatsup/internal/desktop"
	"whatsup/internal/updatecheck"
)

const nativeUpdateChangedEvent = "whatsup:update-changed"

// NativeUpdateNotice says whether a newer release is known. It carries a
// validated version number and no address: the interface opens a fixed page.
type NativeUpdateNotice struct {
	// Latest is the newer release's version, or empty when none is known.
	Latest string `json:"latest"`
	// Checked is true once GitHub has answered during this opt-in.
	Checked bool `json:"checked"`
	// Failed is true when the most recent attempt got no usable answer.
	Failed bool `json:"failed"`
}

func (h *nativeHost) startUpdates(latest func(context.Context) (updatecheck.Version, error)) {
	if h == nil || h.backend == nil || latest == nil {
		return
	}
	h.updatesOnce.Do(func() { go h.runUpdates(latest) })
}

func (h *nativeHost) runUpdates(latest func(context.Context) (updatecheck.Version, error)) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for h.life.Err() == nil {
		select {
		case <-h.life.Done():
			return
		case <-ticker.C:
		case <-h.updatesWake:
		}
		attempted := desktop.CheckForUpdate(h.backend, h.life, time.Now(), latest)
		if attempted && h.life.Err() == nil && h.updateSink != nil {
			h.updateSink(NativeUpdateNotice(desktop.UpdateNotice(h.backend)))
		}
	}
}

func (h *nativeHost) wakeUpdates() {
	select {
	case h.updatesWake <- struct{}{}:
	default:
	}
}

// GetUpdateNotice reads the last published result of the opt-in update check.
// It starts no request and grants no access to storage or contacts.
func (n *nativeLifecycle) GetUpdateNotice() NativeUpdateNotice {
	if n == nil || n.host == nil {
		return NativeUpdateNotice{}
	}
	return NativeUpdateNotice(desktop.UpdateNotice(n.host.backend))
}
