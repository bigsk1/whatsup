package transport

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/disco"
	"tailscale.com/envknob"
)

func TestRealStrictDialUsesDiscoveryWithoutRelayedWireGuard(t *testing.T) {
	var observed derpFrameCounts
	profile := loopbackRelayProfileWithHandler(t, observed.wrap)
	owner, joiner := ongoingRecords(t, profile)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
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

	// Rebuild the joiner from the same saved key. Keep the listener online,
	// with its peer registration and discovery state from the live stream.
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	stop()
	initialAcknowledgments := observed.meowed.Load()
	reconnect, stopReconnect := context.WithTimeout(ctx, 20*time.Second)
	defer stopReconnect()
	start = time.Now()
	server, client = ongoingConnectionPair(t, reconnect, listener, joiner, profile, DirectOnly)
	t.Logf("strict direct dial after restarting the joiner finished in %s", time.Since(start).Round(time.Millisecond))
	requireOngoingBytes(t, client, server)
	requireOngoingBytes(t, server, client)
	if observed.invalid.Load() || observed.meowed.Load() <= initialAcknowledgments || observed.wireguard.Load() != 0 {
		t.Fatal("strict reconnect did not rendezvous without relayed WireGuard")
	}
}

func TestRealStrictDialReconnectsToUnchangedListener(t *testing.T) {
	const priming, reconnecting = 1, 2
	var phase atomic.Int32
	var discarded atomic.Uint64
	var forwarded atomic.Uint64
	var listenerNode, joinerNode []byte
	firstAdvertisement := make(chan struct{}, 1)
	observed := derpFrameCounts{
		dropSendPacket: func(target, packet []byte) bool {
			current := phase.Load()
			if current == 0 || !disco.LooksLikeDiscoWrapper(packet) {
				return false
			}
			// The listener cannot learn the joiner address through DERP.
			// Rendezvous and direct UDP are available in both phases.
			if bytes.Equal(target, listenerNode) {
				if current == reconnecting {
					discarded.Add(1)
				}
				return true
			}
			if bytes.Equal(target, joinerNode) {
				if current == priming {
					// Confirm that first registration emitted an advertisement
					// without letting this client establish a cached UDP path.
					select {
					case firstAdvertisement <- struct{}{}:
					default:
					}
					return true
				}
				forwarded.Add(1)
			}
			return false
		},
	}
	profile := loopbackRelayProfileWithHandler(t, observed.wrap)
	owner, joiner := ongoingRecords(t, profile)
	listenerNode = mustPeerNode(t, owner.LocalNode).AppendTo(nil)
	joinerNode = mustPeerNode(t, joiner.LocalNode).AppendTo(nil)
	phase.Store(priming)
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	listener, err := NewOngoingListener(ctx, OngoingOptions{
		Record: owner, Profile: profile, Policy: DirectOnly, AllowRelayFallback: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	// Register the saved key without creating a WireGuard stream. The
	// original listener stays online and keeps the same known peer after the
	// primer closes its sockets.
	material, err := ongoingOptions(OngoingOptions{
		Record: joiner, Profile: profile, Policy: DirectOnly, AllowRelayFallback: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	primer := &tailcat.Client{
		Server: material.trusted, Key: material.private, DERPMapURL: joiner.RelayServiceURL,
		DisableDERPApplicationStats: true, DirectTrafficOnly: true, Logf: func(string, ...any) {},
	}
	defer primer.Close()
	initial, stopInitial := context.WithTimeout(ctx, 10*time.Second)
	defer stopInitial()
	if _, err := primer.Ping(initial); err != nil {
		t.Fatalf("could not register the saved joiner before reconnect: %v", err)
	}
	select {
	case <-firstAdvertisement:
	case <-initial.Done():
		t.Fatal("listener did not advertise at initial registration")
	}
	if err := primer.Close(); err != nil {
		t.Fatal(err)
	}
	stopInitial()
	firstAcknowledgments := observed.meowed.Load()
	phase.Store(reconnecting)
	defer func() {
		t.Logf("returning dial received %d rendezvous acknowledgments and %d discovery frames from the listener, lost %d discovery frames to the listener", observed.meowed.Load()-firstAcknowledgments, forwarded.Load(), discarded.Load())
	}()

	reconnect, stopReconnect := context.WithTimeout(ctx, 18*time.Second)
	defer stopReconnect()
	server, client := ongoingConnectionPair(t, reconnect, listener, joiner, profile, DirectOnly)
	requireOngoingBytes(t, client, server)
	requireOngoingBytes(t, server, client)
	if discarded.Load() == 0 || forwarded.Load() == 0 || observed.meowed.Load() <= firstAcknowledgments {
		t.Fatal("fixture did not exercise a returning peer without its discovery frames")
	}
	if observed.invalid.Load() || observed.wireguard.Load() != 0 {
		t.Fatal("strict reconnect used an unexpected relay frame")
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
