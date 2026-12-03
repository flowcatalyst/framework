package trace

import (
	crand "crypto/rand"
	"encoding/hex"
	"math/rand/v2"
	"sync"
)

// ID names one trace: 16 bytes, never all zero.
type ID [16]byte

// SpanID names one span: 8 bytes, never all zero.
type SpanID [8]byte

// IsZero reports whether the id is the invalid all-zero id.
func (t ID) IsZero() bool { return t == ID{} }

// String returns the id as 32 lower-case hexadecimal characters.
func (t ID) String() string { return hex.EncodeToString(t[:]) }

// IsZero reports whether the id is the invalid all-zero id.
func (s SpanID) IsZero() bool { return s == SpanID{} }

// String returns the id as 16 lower-case hexadecimal characters.
func (s SpanID) String() string { return hex.EncodeToString(s[:]) }

// IDs makes trace and span ids. Safe for concurrent use.
type IDs struct {
	mu sync.Mutex
	r  *rand.ChaCha8
}

// NewIDs returns a generator seeded from the system's random source.
func NewIDs() *IDs {
	var seed [32]byte
	_, _ = crand.Read(seed[:]) // crypto/rand.Read never fails (Go 1.24+)
	return NewSeededIDs(seed)
}

// NewSeededIDs returns a generator that makes the same ids for the same seed (tests).
func NewSeededIDs(seed [32]byte) *IDs { return &IDs{r: rand.NewChaCha8(seed)} }

// TraceID returns a new trace id.
func (g *IDs) TraceID() ID {
	var id ID
	g.mu.Lock()
	defer g.mu.Unlock()
	for id.IsZero() {
		_, _ = g.r.Read(id[:]) // ChaCha8.Read never fails
	}
	return id
}

// SpanID returns a new span id.
func (g *IDs) SpanID() SpanID {
	var id SpanID
	g.mu.Lock()
	defer g.mu.Unlock()
	for id.IsZero() {
		_, _ = g.r.Read(id[:]) // ChaCha8.Read never fails
	}
	return id
}
