// Package updatecheck asks one fixed public address which WhatsUp release is
// the latest, when the person has switched that on. It reads a version number
// from a redirect. It downloads no file and installs nothing.
package updatecheck

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GitHub answers this address with a redirect to the newest release's tag.
const latestURL = "https://github.com/bigsk1/whatsup/releases/latest"
const tagPrefix = "https://github.com/bigsk1/whatsup/releases/tag/v"
const releaseHost = "github.com:443"

const (
	// Interval is the wait after an answer; RetryInterval the wait after a failure.
	Interval      = 24 * time.Hour
	RetryInterval = time.Hour
	requestLimit  = 15 * time.Second
)

var ErrUnavailable = errors.New("the latest version could not be checked")

type Version struct{ Major, Minor, Patch int }

var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})$`)

// ParseVersion accepts exactly three bounded decimal numbers, as in "0.2.5".
func ParseVersion(text string) (Version, bool) {
	parts := versionPattern.FindStringSubmatch(text)
	if parts == nil {
		return Version{}, false
	}
	var numbers [3]int
	for index := range numbers {
		value, err := strconv.Atoi(parts[index+1])
		if err != nil {
			return Version{}, false
		}
		numbers[index] = value
	}
	return Version{numbers[0], numbers[1], numbers[2]}, true
}

func (v Version) String() string {
	return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) + "." + strconv.Itoa(v.Patch)
}

func (v Version) Newer(than Version) bool {
	if v.Major != than.Major {
		return v.Major > than.Major
	}
	if v.Minor != than.Minor {
		return v.Minor > than.Minor
	}
	return v.Patch > than.Patch
}

// Latest returns the version of the newest published release. The request
// carries no version, device or installation identifier, keeps no cookie, uses
// no proxy and follows no redirect. The connection can only go to GitHub.
func Latest(ctx context.Context) (Version, error) {
	if ctx == nil || ctx.Err() != nil {
		return Version{}, ErrUnavailable
	}
	work, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(_ context.Context, network, target string) (net.Conn, error) {
			if target != releaseHost {
				return nil, ErrUnavailable
			}
			// The transport may detach its dial context from the request. Bind
			// the actual socket setup to the revocable attempt and its timeout.
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(work, network, target)
		},
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS13},
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  5 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
		DisableKeepAlives:      true,
	}
	defer transport.CloseIdleConnections()
	return latest(work, transport, latestURL, tagPrefix)
}

func latest(ctx context.Context, transport http.RoundTripper, address, prefix string) (Version, error) {
	if ctx == nil || ctx.Err() != nil || transport == nil {
		return Version{}, ErrUnavailable
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, address, nil)
	if err != nil {
		return Version{}, ErrUnavailable
	}
	request.Header.Set("User-Agent", "WhatsUp")
	response, err := client.Do(request)
	if err != nil {
		return Version{}, ErrUnavailable
	}
	_ = response.Body.Close()
	if response.StatusCode < 300 || response.StatusCode > 399 {
		return Version{}, ErrUnavailable
	}
	// Only the version number is taken from the answer. The page a person is
	// later sent to is a fixed address in the app, never this header.
	location := response.Header.Get("Location")
	if !strings.HasPrefix(location, prefix) {
		return Version{}, ErrUnavailable
	}
	version, ok := ParseVersion(strings.TrimPrefix(location, prefix))
	if !ok {
		return Version{}, ErrUnavailable
	}
	return version, nil
}

// State is what the interface may show. It holds no address and no content
// from the network other than a validated version number.
type State struct {
	// Latest is the newer release's version, or empty when none is known.
	Latest string `json:"latest"`
	// Checked is true once an answer has arrived during this opt-in.
	Checked bool `json:"checked"`
	// Failed is true when the most recent attempt got no usable answer.
	Failed bool `json:"failed"`
}

// Receipt is stored with the encrypted device preferences while the check is
// enabled. A pending attempt is saved before contacting GitHub, so a crash or
// cancellation still counts toward the retry interval.
type Receipt struct {
	AttemptedAt int64 `json:"attemptedAt"`
	Pending     bool  `json:"pending,omitempty"`
	Result      State `json:"result"`
}

func (r Receipt) Due(now time.Time) bool {
	if r.AttemptedAt == 0 {
		return true
	}
	interval := Interval
	if r.Pending || r.Result.Failed {
		interval = RetryInterval
	}
	attempted := time.UnixMilli(r.AttemptedAt)
	return now.Before(attempted) || !now.Before(attempted.Add(interval))
}
