package protect

import (
	"time"
)

// The hooks of the package's own tests. None of them is reachable from an application.

// SetRandom replaces the source of nonces, keys and key ids: the vectors seal with a fixed nonce.
func (p *Protector) SetRandom(f func([]byte) error) { p.random = f }

// SetLockTimes shortens the lease and the wait of the key's lock.
func (p *Protector) SetLockTimes(lease, wait time.Duration) { p.lockLease, p.lockWait = lease, wait }

// ReadSecret is what a client's secret holds: "ring" with the kids, "erased" with the marker's
// instant (zero when it has none), or "refused".
func ReadSecret(text string) (outcome string, kids []string, erasedAt time.Time) {
	if at, ok := parseMarker(text); ok {
		return "erased", nil, at
	}
	ring, err := parseRing(text)
	if err != nil {
		return "refused", nil, time.Time{}
	}
	for _, k := range ring {
		kids = append(kids, k.kid)
	}
	return "ring", kids, time.Time{}
}

// RingError is the text of the error a secret that is not a key ring is refused with.
func RingError(text string) string {
	if _, err := parseRing(text); err != nil {
		return err.Error()
	}
	return ""
}
