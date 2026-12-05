package channel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"testing"
	"time"

	"whatsup/internal/keyexchange"
	"whatsup/internal/keyexchange/keyexchangetest"
)

func TestPairingNegotiatesTheRequiredKeyExchange(t *testing.T) {
	server, client := pair(t, time.Now().Add(time.Minute))
	for _, session := range []*Session{server, client} {
		if state := session.state.tls.ConnectionState(); state.CurveID != keyexchange.Required {
			t.Fatalf("pairing negotiated %v", state.CurveID)
		}
	}
}

// invitedPeer completes TLS with the exact expected identity and invitation,
// so that only its key exchange offer decides the outcome. It returns the
// group the production side accepted, or zero when it refused.
func invitedPeer(t *testing.T, productionInviter bool, groups []tls.CurveID) tls.CurveID {
	t.Helper()
	owner, candidate := device(t), device(t)
	id, expires := [16]byte{1}, time.Now().Add(time.Minute)
	left, right := keyexchangetest.SocketPair(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan sessionResult, 1)
	peer := candidate
	if productionInviter {
		go func() { session, err := NewServer(ctx, left, owner, id, expires); done <- sessionResult{session, err} }()
	} else {
		peer = owner
		go func() {
			session, err := NewClient(ctx, left, candidate, owner.PublicKey(), id, expires)
			done <- sessionResult{session, err}
		}()
	}
	now := time.Now()
	certificate, err := newCertificate(peer, now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	config := &tls.Config{
		InsecureSkipVerify: true, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
		Certificates: []tls.Certificate{certificate}, ClientAuth: tls.RequireAnyClientCert,
		NextProtos: []string{invitationProtocol(id)}, CurvePreferences: groups,
	}
	_ = right.SetDeadline(time.Now().Add(5 * time.Second))
	var connection *tls.Conn
	if productionInviter {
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

func TestInvitedPeerWithoutTheRequiredKeyExchangeIsRefused(t *testing.T) {
	for _, productionInviter := range []bool{true, false} {
		for name, groups := range map[string][]tls.CurveID{
			"classical":        {tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521},
			"other-hybrids":    {tls.X25519MLKEM768, tls.SecP256r1MLKEM768},
			"all-but-required": {tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.MLKEM1024, tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521},
		} {
			t.Run(fmt.Sprintf("inviter=%v/%s", productionInviter, name), func(t *testing.T) {
				if group := invitedPeer(t, productionInviter, groups); group != 0 {
					t.Fatalf("an invited peer was accepted on %v", group)
				}
			})
		}
	}
}

// A peer that leaves the choice to crypto/tls, as releases before this policy
// did, offers the required group among others and is moved onto it.
func TestInvitedPeerWithLibraryDefaultGroupsIsMovedToTheRequiredKeyExchange(t *testing.T) {
	for _, productionInviter := range []bool{true, false} {
		t.Run(fmt.Sprintf("inviter=%v", productionInviter), func(t *testing.T) {
			if group := invitedPeer(t, productionInviter, nil); group != keyexchange.Required {
				t.Fatalf("library-default peer ended on %v", group)
			}
		})
	}
}

// The offer limit alone would refuse these peers. The verifier is checked
// separately because it is what remains if a configuration loses that limit.
func TestVerifierRejectsAnyOtherNegotiatedKeyExchange(t *testing.T) {
	owner, candidate := device(t), device(t)
	id, now := [16]byte{1}, time.Now()
	certificate, err := newCertificate(candidate, now, now.Add(MaxLifetime))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	state := tls.ConnectionState{Version: tls.VersionTLS13, CurveID: keyexchange.Required, NegotiatedProtocol: invitationProtocol(id), PeerCertificates: []*x509.Certificate{parsed}}
	if _, err := verifyPeer(state, owner.PublicKey(), candidate.PublicKey(), id, now); err != nil {
		t.Fatalf("required key exchange rejected: %v", err)
	}
	for _, group := range []tls.CurveID{0, tls.X25519, tls.CurveP384, tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.MLKEM1024} {
		state.CurveID = group
		if _, err := verifyPeer(state, owner.PublicKey(), candidate.PublicKey(), id, now); err == nil {
			t.Fatalf("verifier accepted key exchange %v", group)
		}
	}
}
