package keyexchange

import (
	"crypto/tls"
	"testing"
)

func TestOnlyOneHybridGroupIsOfferedAndAccepted(t *testing.T) {
	groups := Groups()
	if len(groups) != 1 || groups[0] != tls.SecP384r1MLKEM1024 || Required != tls.SecP384r1MLKEM1024 {
		t.Fatalf("offered key exchange groups changed: %v", groups)
	}
	groups[0] = tls.X25519
	if Groups()[0] != Required {
		t.Fatal("a caller changed the shared group list")
	}
	if !Negotiated(tls.ConnectionState{CurveID: Required}) {
		t.Fatal("the required group was not recognised")
	}
	for _, other := range []tls.CurveID{0, tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521, tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.MLKEM1024} {
		if Negotiated(tls.ConnectionState{CurveID: other}) {
			t.Fatalf("group %v was accepted", other)
		}
	}
}
