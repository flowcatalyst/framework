package trace

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The W3C Trace Context header names.
const (
	HeaderTraceparent = "traceparent"
	HeaderTracestate  = "tracestate"
)

const (
	traceparentLen = 55
	stateMax       = 512
	stateKey       = "fw"
)

// SpanContext is what one span says of itself to the next process: its trace, its own id, whether
// the trace is being kept, and the trace's opaque state.
type SpanContext struct {
	TraceID ID
	SpanID  SpanID
	// Sampled is bit 0 of the flags: the sender is keeping the trace.
	Sampled bool
	// State is the tracestate header's value, "" when there is none.
	State string
}

// IsValid reports whether both ids are set.
func (c SpanContext) IsValid() bool { return !c.TraceID.IsZero() && !c.SpanID.IsZero() }

// Traceparent returns the traceparent header's value, version 00.
func (c SpanContext) Traceparent() string {
	flags := "00"
	if c.Sampled {
		flags = "01"
	}
	return "00-" + c.TraceID.String() + "-" + c.SpanID.String() + "-" + flags
}

// ParseTraceparent reads a traceparent header's value. Anything that is not a well-formed value
// with ids that are not all zero is refused: the caller treats it as absent.
func ParseTraceparent(s string) (SpanContext, bool) {
	if len(s) < traceparentLen || s[2] != '-' || s[35] != '-' || s[52] != '-' {
		return SpanContext{}, false
	}
	var version, flags [1]byte
	if !lowerHex(version[:], s[0:2]) || version[0] == 0xff {
		return SpanContext{}, false
	}
	if version[0] == 0 && len(s) != traceparentLen {
		return SpanContext{}, false
	}
	if len(s) > traceparentLen && s[traceparentLen] != '-' {
		return SpanContext{}, false
	}
	var c SpanContext
	if !lowerHex(c.TraceID[:], s[3:35]) || !lowerHex(c.SpanID[:], s[36:52]) || !lowerHex(flags[:], s[53:55]) {
		return SpanContext{}, false
	}
	if !c.IsValid() {
		return SpanContext{}, false
	}
	c.Sampled = flags[0]&1 == 1
	return c, true
}

// lowerHex decodes src, which must be exactly 2*len(dst) lower-case hexadecimal characters.
func lowerHex(dst []byte, src string) bool {
	if len(src) != 2*len(dst) {
		return false
	}
	for i := range dst {
		hi, ok1 := nibble(src[2*i])
		lo, ok2 := nibble(src[2*i+1])
		if !ok1 || !ok2 {
			return false
		}
		dst[i] = hi<<4 | lo
	}
	return true
}

func nibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	default:
		return 0, false
	}
}

// ValidState reports whether a tracestate value may be passed on: at most 512 characters of
// visible ASCII.
func ValidState(s string) bool {
	if len(s) > stateMax {
		return false
	}
	for i := range len(s) {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// Extract reads the trace context of a request's headers. More than one traceparent header, or an
// invalid one, is no context. A tracestate that may not be passed on is dropped.
func Extract(h http.Header) (SpanContext, bool) {
	values := h.Values(HeaderTraceparent)
	if len(values) != 1 {
		return SpanContext{}, false
	}
	c, ok := ParseTraceparent(strings.TrimSpace(values[0]))
	if !ok {
		return SpanContext{}, false
	}
	if state := strings.Join(h.Values(HeaderTracestate), ","); ValidState(state) {
		c.State = state
	}
	return c, true
}

// Inject writes the context to a request's or a response's headers. An invalid context writes
// nothing.
func Inject(h http.Header, c SpanContext) {
	if !c.IsValid() {
		return
	}
	h.Set(HeaderTraceparent, c.Traceparent())
	if c.State != "" {
		h.Set(HeaderTracestate, c.State)
	}
}

// StateWrittenAt returns state with the framework's entry saying when an outbox row was written
// (whole seconds), placed first as the specification asks of the party that changes the state.
// Entries are dropped from the end when the result would be longer than 512 characters.
func StateWrittenAt(state string, t time.Time) string {
	members := []string{stateKey + "=t" + strconv.FormatInt(t.Unix(), 10)}
	for m := range strings.SplitSeq(state, ",") {
		m = strings.TrimSpace(m)
		if key, _, ok := strings.Cut(m, "="); !ok || key == stateKey {
			continue
		}
		members = append(members, m)
	}
	for len(strings.Join(members, ",")) > stateMax {
		members = members[:len(members)-1]
	}
	return strings.Join(members, ",")
}

// LateAfter is how long after its row was written a delivery still continues the producer's trace.
// A later one starts a new trace that links back, so a trace does not stay open for days.
const LateAfter = time.Hour

// StateWithoutWrittenAt returns state without the framework's entry: what an outgoing call passes
// on, since the entry speaks of an outbox row and not of a call made now.
func StateWithoutWrittenAt(state string) string {
	if !strings.Contains(state, stateKey+"=") {
		return state
	}
	var members []string
	for m := range strings.SplitSeq(state, ",") {
		m = strings.TrimSpace(m)
		if key, _, ok := strings.Cut(m, "="); !ok || key == stateKey {
			continue
		}
		members = append(members, m)
	}
	return strings.Join(members, ",")
}

// WrittenAt reads the framework's entry of a tracestate: when the outbox row a delivery comes from
// was written. False when the entry is missing or malformed.
func WrittenAt(state string) (time.Time, bool) {
	for m := range strings.SplitSeq(state, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(m), "=")
		if !ok || key != stateKey {
			continue
		}
		if len(value) < 2 || len(value) > 13 || value[0] != 't' {
			return time.Time{}, false
		}
		for i := 1; i < len(value); i++ {
			if value[i] < '0' || value[i] > '9' {
				return time.Time{}, false
			}
		}
		sec, err := strconv.ParseInt(value[1:], 10, 64)
		if err != nil {
			return time.Time{}, false
		}
		return time.Unix(sec, 0).UTC(), true
	}
	return time.Time{}, false
}
