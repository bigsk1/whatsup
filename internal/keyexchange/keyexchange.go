// Package keyexchange is the single definition of the TLS 1.3 key exchange
// that WhatsUp's own pairing and saved-contact handshakes accept. It selects a
// standard group implemented by crypto/tls and defines no cryptography.
package keyexchange

import "crypto/tls"

// Required combines P-384 with ML-KEM-1024. The session key stays secret while
// either part holds, so recorded traffic does not depend on elliptic curves
// alone. No classical-only group is offered or accepted: crypto/tls would
// otherwise fall back to one whenever a peer asked for it.
const Required = tls.SecP384r1MLKEM1024

// Groups is the complete tls.Config.CurvePreferences value for both roles.
func Groups() []tls.CurveID { return []tls.CurveID{Required} }

// Negotiated reports whether a connection used the required key exchange. A
// configuration without Groups could complete a handshake on a library
// default, so callers check the result as well as restricting the offer.
func Negotiated(state tls.ConnectionState) bool { return state.CurveID == Required }
