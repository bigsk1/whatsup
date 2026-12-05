package transport

import (
	"context"
	"errors"
	"testing"
	"time"

	"tailscale.com/envknob"
)

func TestRealStrictDialUsesDiscoveryWithoutRelayedWireGuard(t *testing.T) {
	var observed derpFrameCounts
	profile := loopbackRelayProfileWithHandler(t, observed.wrap)
	owner, joiner := ongoingRecords(t, profile)
	ctx, cancel := context.WithTimeout(context.Background(), 23*time.Second)
	defer cancel()
	listener, err := NewOngoingListener(ctx, OngoingOptions{
		Record: owner, Profile: profile, Policy: DirectOnly, AllowRelayFallback: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	// Give this loopback startup less than the normal 20-second dial budget.
	// Waiting through two WireGuard retry intervals would miss this deadline.
	startup, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	start := time.Now()
	server, client := ongoingConnectionPair(t, startup, listener, joiner, profile, DirectOnly)
	t.Logf("strict direct dial finished in %s", time.Since(start).Round(time.Millisecond))
	requireOngoingBytes(t, client, server)
	requireOngoingBytes(t, server, client)
	if observed.invalid.Load() || observed.meowed.Load() == 0 || observed.wireguard.Load() != 0 {
		t.Fatal("strict direct startup did not use discovery without relayed WireGuard")
	}
}

func TestRealStrictInvitationDialCancelsWhileWaitingForDirect(t *testing.T) {
	envknob.SetenvForTest(t, "TS_DEBUG_NEVER_DIRECT_UDP", "true")
	var observed derpFrameCounts
	profile := loopbackRelayProfileWithHandler(t, observed.wrap)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	listener, err := NewInvitationListener(ctx, InvitationOptions{
		Profile: profile, Policy: DirectOnly, AllowRelayFallback: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	endpoint, err := listener.AddrEndpoint()
	if err != nil {
		t.Fatal(err)
	}

	dial, stop := context.WithCancel(ctx)
	defer stop()
	result := make(chan error, 1)
	go func() {
		conn, err := DialInvitation(dial, endpoint, profile, DirectOnly, true)
		if conn != nil {
			_ = conn.Close()
		}
		result <- err
	}()
	check := time.NewTicker(20 * time.Millisecond)
	defer check.Stop()
	for observed.meowed.Load() == 0 {
		select {
		case err := <-result:
			t.Fatalf("invitation dial exited before rendezvous: %v", err)
		case <-ctx.Done():
			t.Fatal("relay never observed invitation rendezvous")
		case <-check.C:
		}
	}
	stop()
	select {
	case err := <-result:
		if !errors.Is(err, ErrInvitationTransport) {
			t.Fatalf("unexpected canceled invitation result: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceling the invitation left the direct wait running")
	}
	if observed.invalid.Load() || observed.wireguard.Load() != 0 {
		t.Fatal("strict invitation used an unexpected relay frame")
	}
}
