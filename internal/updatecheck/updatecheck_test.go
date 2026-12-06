package updatecheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseVersionAcceptsOnlyThreeBoundedNumbers(t *testing.T) {
	for text, want := range map[string]Version{"0.2.5": {0, 2, 5}, "1.0.0": {1, 0, 0}, "12.345.6789": {12, 345, 6789}} {
		got, ok := ParseVersion(text)
		if !ok || got != want || got.String() != text {
			t.Fatalf("%q parsed as %v, %v", text, got, ok)
		}
	}
	for _, text := range []string{"", "0.2", "0.2.5.1", "v0.2.5", "0.2.5 ", " 0.2.5", "0.02.5", "0.2.-5", "0.2.5-rc1", "0.2.5+build",
		"0.2.12345", "0.2.5\n", "0.2.5/../x", "0.2.5?x=1", "0.2.5#x", "٠.٢.٥", "1e3.0.0"} {
		if got, ok := ParseVersion(text); ok {
			t.Fatalf("%q was accepted as %v", text, got)
		}
	}
}

func TestNewerComparesNumbersNotText(t *testing.T) {
	current := Version{0, 2, 5}
	for _, newer := range []Version{{0, 2, 6}, {0, 2, 10}, {0, 3, 0}, {0, 10, 0}, {1, 0, 0}} {
		if !newer.Newer(current) || current.Newer(newer) {
			t.Fatalf("%v should be newer than %v", newer, current)
		}
	}
	for _, other := range []Version{{0, 2, 5}, {0, 2, 4}, {0, 1, 99}} {
		if other.Newer(current) {
			t.Fatalf("%v is not newer than %v", other, current)
		}
	}
}

func TestLatestReadsOnlyTheRedirectAndSendsNoIdentifier(t *testing.T) {
	var followed atomic.Int32
	var seen http.Header
	var method string
	location := ""
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/latest" {
			followed.Add(1)
			return
		}
		method, seen = r.Method, r.Header.Clone()
		// A real answer offers cookies. None may be kept or sent back.
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "synthetic"})
		if location != "" {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
		}
	}))
	defer server.Close()
	transport := server.Client().Transport
	prefix := server.URL + "/tag/v"
	ask := func() (Version, error) { return latest(context.Background(), transport, server.URL+"/latest", prefix) }

	location = prefix + "0.2.6"
	for attempt := 0; attempt < 2; attempt++ {
		version, err := ask()
		if err != nil || version != (Version{0, 2, 6}) {
			t.Fatalf("got %v, %v", version, err)
		}
		if method != http.MethodHead || seen.Get("User-Agent") != "WhatsUp" || seen.Get("Cookie") != "" || seen.Get("Referer") != "" || seen.Get("Authorization") != "" {
			t.Fatalf("unexpected request %s %v", method, seen)
		}
		for name := range seen {
			if name != "User-Agent" {
				t.Fatalf("unexpected request header %q", name)
			}
		}
	}
	if followed.Load() != 0 {
		t.Fatal("the redirect was followed")
	}

	for _, bad := range []string{"", "https://example.invalid/tag/v0.2.6", prefix + "0.2", prefix + "0.2.6/assets", prefix + "0.2.6?download=1",
		prefix + "9.9.9-rc1", server.URL + "/tag/0.2.6", "/tag/v0.2.6"} {
		location = bad
		if version, err := ask(); err != ErrUnavailable {
			t.Fatalf("location %q gave %v, %v", bad, version, err)
		}
	}
	if followed.Load() != 0 {
		t.Fatal("a rejected redirect was followed")
	}
	if _, err := latest(context.Background(), transport, server.URL+"/missing", prefix); err != ErrUnavailable {
		t.Fatal("a non-redirect answer was accepted")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	location = prefix + "0.2.6"
	if _, err := latest(cancelled, transport, server.URL+"/latest", prefix); err != ErrUnavailable {
		t.Fatal("a cancelled request reported a version")
	}
}

func TestLatestCancelsAnInFlightHEAD(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		close(started)
		select {
		case <-request.Context().Done():
			close(stopped)
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := latest(ctx, server.Client().Transport, server.URL, server.URL+"/tag/v")
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("the HTTPS request did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err != ErrUnavailable {
			t.Fatalf("cancelled request returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the HTTPS request did not return after cancellation")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not see the HTTPS request close")
	}
}
