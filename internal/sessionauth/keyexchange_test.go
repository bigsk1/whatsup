package sessionauth

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	"whatsup/internal/keyexchange"
	"whatsup/internal/keyexchange/keyexchangetest"
)

func TestSavedContactsNegotiateTheRequiredKeyExchange(t *testing.T) {
	a, b := optionsPair(t)
	server, client := connect(t, a, b)
	if server.err != nil || client.err != nil {
		t.Fatal(server.err, client.err)
	}
	for _, session := range []*Session{server.session, client.session} {
		if state := session.state.tls.ConnectionState(); state.CurveID != keyexchange.Required {
			t.Fatalf("saved contact negotiated %v", state.CurveID)
		}
	}
}

// pinnedPeer completes TLS as the exact approved identity, so that only its
// key exchange offer decides the outcome. It returns the group the production
// side accepted, or zero when it refused.
func pinnedPeer(t *testing.T, productionServer bool, groups []tls.CurveID) tls.CurveID {
	t.Helper()
	a, b := optionsPair(t)
	production, peer := a, b
	if !productionServer {
		production, peer = b, a
	}
	left, right := keyexchangetest.SocketPair(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan result, 1)
	go func() { session, err := Authenticate(ctx, left, production); done <- result{session, err} }()
	now := time.Now()
	certificate, err := newCertificate(peer.Local, now, now.Add(MaxLifetime))
	if err != nil {
		t.Fatal(err)
	}
	config := &tls.Config{
		InsecureSkipVerify: true, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
		Certificates: []tls.Certificate{certificate}, ClientAuth: tls.RequireAnyClientCert, CurvePreferences: groups,
		NextProtos: []string{callProtocol + "." + a.ContactID + "." + base64.RawURLEncoding.EncodeToString(a.Association[:])},
	}
	_ = right.SetDeadline(time.Now().Add(5 * time.Second))
	var connection *tls.Conn
	if productionServer {
		connection = tls.Client(right, config)
	} else {
		connection = tls.Server(right, config)
	}
	_ = connection.HandshakeContext(ctx)
	got := <-done
	if got.session == nil {
		if got.err == nil {
			t.Fatal("refusal carried no error")
		}
		return 0
	}
	defer got.session.Close()
	return got.session.state.tls.ConnectionState().CurveID
}

func TestPinnedPeerWithoutTheRequiredKeyExchangeIsRefused(t *testing.T) {
	for _, productionServer := range []bool{true, false} {
		for name, groups := range map[string][]tls.CurveID{
			"classical":        {tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521},
			"other-hybrids":    {tls.X25519MLKEM768, tls.SecP256r1MLKEM768},
			"all-but-required": {tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.MLKEM1024, tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521},
		} {
			t.Run(fmt.Sprintf("server=%v/%s", productionServer, name), func(t *testing.T) {
				if group := pinnedPeer(t, productionServer, groups); group != 0 {
					t.Fatalf("a pinned peer was accepted on %v", group)
				}
			})
		}
	}
}

// A peer that leaves the choice to crypto/tls, as releases before this policy
// did, offers the required group among others and is moved onto it.
func TestPeerWithLibraryDefaultGroupsIsMovedToTheRequiredKeyExchange(t *testing.T) {
	for _, productionServer := range []bool{true, false} {
		t.Run(fmt.Sprintf("server=%v", productionServer), func(t *testing.T) {
			if group := pinnedPeer(t, productionServer, nil); group != keyexchange.Required {
				t.Fatalf("library-default peer ended on %v", group)
			}
		})
	}
}
