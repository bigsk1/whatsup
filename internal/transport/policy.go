// Package transport isolates the reviewed Tailcat dependency from application policy.
// Nothing in this package is bound directly to the frontend.
package transport

import "errors"

// Policy is the permitted application payload path. The zero value fails closed.
type Policy uint8

const (
	invalidPolicy Policy = iota
	DirectOnly
	RelayFallback
)

var (
	ErrRelayConsentRequired = errors.New("selected relay service requires explicit approval")
	ErrInvalidPolicy        = errors.New("unknown delivery policy")
)

// ValidatePolicy is called before constructing or starting a transport. Tailcat's
// path status is intentionally not used: a snapshot cannot control retransmission.
// Even direct-only transport needs approval to contact the selected service for
// discovery. Active transport policy determines whether it can carry payloads.
func ValidatePolicy(policy Policy, relayApproved bool) error {
	switch policy {
	case DirectOnly, RelayFallback:
		if !relayApproved {
			return ErrRelayConsentRequired
		}
		return nil
	default:
		return ErrInvalidPolicy
	}
}
