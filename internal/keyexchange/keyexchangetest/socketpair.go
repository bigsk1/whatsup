// Package keyexchangetest supplies the connection that tests need when one
// side offers crypto/tls's default key exchange groups, as releases before
// the keyexchange policy did.
package keyexchangetest

import (
	"net"
	"testing"
)

// SocketPair returns a connected loopback TCP pair, closed with the test. A
// default-group client reaches the required group through a HelloRetryRequest,
// during which both ends write a change-cipher-spec record before reading.
// net.Pipe has no buffer, so that exchange never completes on it.
func SocketPair(t testing.TB) (net.Conn, net.Conn) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() { connection, _ := listener.Accept(); accepted <- connection }()
	dialed, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	other := <-accepted
	if other == nil {
		_ = dialed.Close()
		t.Fatal("loopback accept failed")
	}
	t.Cleanup(func() { _ = dialed.Close(); _ = other.Close() })
	return dialed, other
}
