package transport

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/derp"
	"tailscale.com/envknob"
	"tailscale.com/types/key"
)

func TestRealDirectTrafficOnlyKeepsWireGuardOffRelay(t *testing.T) {
	// This suppresses direct discovery before any peer has an endpoint, while
	// preserving UDP socket teardown and all DERP traffic. The Automatic case
	// also proves that the fixture actually forces a usable relayed path.
	envknob.SetenvForTest(t, "TS_DEBUG_NEVER_DIRECT_UDP", "true")
	for _, test := range []struct {
		name   string
		policy Policy
	}{
		{"automatic relays WireGuard", RelayFallback},
		{"direct only allows discovery", DirectOnly},
	} {
		t.Run(test.name, func(t *testing.T) {
			var observed derpFrameCounts
			profile := loopbackRelayProfileWithHandler(t, observed.wrap)
			owner, joiner := ongoingRecords(t, profile)
			ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
			defer cancel()
			listener, err := NewOngoingListener(ctx, OngoingOptions{Record: owner, Profile: profile, Policy: test.policy, AllowRelayFallback: true})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			if test.policy == DirectOnly {
				dial, stop := context.WithTimeout(ctx, 7*time.Second)
				defer stop()
				conn, err := DialOngoing(dial, joiner, profile, DirectOnly, true)
				if conn != nil {
					_ = conn.Close()
				}
				if err == nil || dial.Err() == nil {
					t.Fatal("direct-only session did not wait for a direct route")
				}
				if n := observed.wireguard.Load(); n != 0 {
					t.Fatalf("relay received %d WireGuard packets in direct-only mode", n)
				}
			} else {
				server, client := ongoingConnectionPair(t, ctx, listener, joiner, profile, RelayFallback)
				requireOngoingBytes(t, client, server)
				requireOngoingBytes(t, server, client)
				if server.(*ongoingServerConn).Path() != PathRelayed || client.(*ongoingClientConn).Path() != PathRelayed || observed.wireguard.Load() == 0 {
					t.Fatal("Automatic control did not exchange WireGuard packets through the relay")
				}
			}
			if observed.invalid.Load() || observed.meowed.Load() == 0 {
				t.Fatal("relay observer did not verify Tailcat rendezvous")
			}
		})
	}
}

func TestRealDirectTrafficOnlyGuardsRawWireGuardSend(t *testing.T) {
	envknob.SetenvForTest(t, "TS_DEBUG_NEVER_DIRECT_UDP", "true")
	for _, test := range []struct {
		name   string
		policy Policy
	}{
		{"automatic control sends", RelayFallback},
		{"strict dial blocks a learned relay route", DirectOnly},
	} {
		t.Run(test.name, func(t *testing.T) {
			var observed derpFrameCounts
			profile := loopbackRelayProfileWithHandler(t, observed.wrap)
			owner, joiner := ongoingRecords(t, profile)
			ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
			defer cancel()
			listener, err := NewOngoingListener(ctx, OngoingOptions{
				Record: owner, Profile: profile, Policy: RelayFallback, AllowRelayFallback: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			material, err := ongoingOptions(OngoingOptions{
				Record: joiner, Profile: profile, Policy: test.policy, AllowRelayFallback: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			client := &tailcat.Client{
				Server: material.trusted, Key: material.private, DERPMapURL: joiner.RelayServiceURL,
				DisableDERPApplicationStats: true, DirectTrafficOnly: test.policy == DirectOnly,
				Logf: func(string, ...any) {},
			}
			defer client.Close()
			// Receiving Meowed teaches magicsock the peer's last-used DERP route.
			if _, err := client.Ping(ctx); err != nil {
				t.Fatalf("DERP rendezvous failed: %v", err)
			}
			if observed.meowed.Load() == 0 || observed.wireguard.Load() != 0 || observed.invalid.Load() {
				t.Fatal("relay did not observe a clean rendezvous")
			}

			// The generic dial starts TCP without DialTCPPort's discovery wait.
			// Exercise the packet gate by letting WireGuard attempt a handshake
			// while the established DERP route is the only usable path.
			dial, stop := context.WithTimeout(ctx, 3*time.Second)
			defer stop()
			raw, err := client.Dial(dial, "tcp", listener.state.listener.Addr().String())
			if err == nil {
				defer raw.Close()
			}
			if observed.invalid.Load() {
				t.Fatal("relay observer lost frame alignment")
			}
			if test.policy == DirectOnly {
				if n := observed.wireguard.Load(); n != 0 {
					t.Fatalf("strict raw dial leaked %d WireGuard packets to DERP", n)
				}
				if err == nil || dial.Err() == nil {
					t.Fatalf("strict raw dial did not reach its deadline: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Automatic raw dial could not use the available relay: %v", err)
			}
			server, err := listener.Accept(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			requireOngoingBytes(t, raw, server)
			requireOngoingBytes(t, server, raw)
			if observed.wireguard.Load() == 0 {
				t.Fatal("Automatic raw dial did not send WireGuard packets to DERP")
			}
		})
	}
}

type derpFrameCounts struct {
	meowed         atomic.Uint64
	wireguard      atomic.Uint64
	invalid        atomic.Bool
	dropSendPacket func(target, packet []byte) bool
}

func (c *derpFrameCounts) wrap(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		handler.ServeHTTP(&derpObservedResponse{ResponseWriter: w, counts: c}, request)
	})
}

type derpObservedResponse struct {
	http.ResponseWriter
	counts *derpFrameCounts
}

func (w *derpObservedResponse) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buffered, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	// The handler may replace the returned bufio.Reader. Observe reads on
	// the connection and preserve any bytes buffered during HTTP upgrade.
	observed := &derpObservedConn{Conn: conn, source: buffered.Reader, counts: w.counts}
	return observed, bufio.NewReadWriter(bufio.NewReader(observed), buffered.Writer), nil
}

type derpObservedConn struct {
	net.Conn
	source  *bufio.Reader
	counts  *derpFrameCounts
	pending []byte
}

func (c *derpObservedConn) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	for len(c.pending) == 0 {
		var header [derp.FrameHeaderLen]byte
		if _, err := io.ReadFull(c.source, header[:]); err != nil {
			return 0, err
		}
		payloadLen := binary.BigEndian.Uint32(header[1:])
		if payloadLen > derp.MaxPacketSize+2*key.NodePublicRawLen {
			c.counts.invalid.Store(true)
			return 0, errors.New("unexpected frame size in disposable relay")
		}
		frame := make([]byte, derp.FrameHeaderLen+int(payloadLen))
		copy(frame, header[:])
		payload := frame[derp.FrameHeaderLen:]
		if _, err := io.ReadFull(c.source, payload); err != nil {
			return 0, err
		}
		if derp.FrameType(header[0]) == derp.FrameSendPacket && len(payload) >= key.NodePublicRawLen+4 {
			target, packet := payload[:key.NodePublicRawLen], payload[key.NodePublicRawLen:]
			if tailcat.IsMeowedPacket(packet) {
				c.counts.meowed.Add(1)
			}
			// WireGuard initiation, response, cookie and transport data
			// use message types 1–4 in the first little-endian word.
			if messageType := binary.LittleEndian.Uint32(packet); messageType >= 1 && messageType <= 4 {
				c.counts.wireguard.Add(1)
			}
			if drop := c.counts.dropSendPacket; drop != nil && drop(target, packet) {
				continue
			}
		}
		c.pending = frame
	}
	n := copy(dst, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}
