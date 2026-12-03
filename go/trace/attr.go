package trace

import (
	"time"
	"unicode/utf8"
)

// The limits of the tracing contract, section 6.3.
const (
	maxAttrs     = 32
	maxEvents    = 32
	maxValue     = 200
	maxQueryText = 4000
	// AttrQueryText is the one attribute allowed a longer value: a statement's text with its
	// placeholders, never the values bound to them.
	AttrQueryText = "db.query.text"
	// AttrErrorType is the Go type of the error a span failed with.
	AttrErrorType = "error.type"
	// AttrTruncated marks a root whose part dropped spans over the limit.
	AttrTruncated = "fw.trace.truncated"
)

// AttrType is the type of an attribute's value.
type AttrType uint8

// The attribute value types.
const (
	TypeString AttrType = iota
	TypeInt
	TypeBool
	TypeFloat
)

// Attr is one attribute of a span or of an event: a key and a value of one of four types.
type Attr struct {
	Key string
	typ AttrType
	s   string
	i   int64
	f   float64
}

// String returns a string attribute. The value is cut to 200 characters when it is set on a span
// ([AttrQueryText] to 4000).
func String(key, value string) Attr { return Attr{Key: key, typ: TypeString, s: value} }

// Int returns an integer attribute.
func Int(key string, value int64) Attr { return Attr{Key: key, typ: TypeInt, i: value} }

// Bool returns a boolean attribute.
func Bool(key string, value bool) Attr {
	a := Attr{Key: key, typ: TypeBool}
	if value {
		a.i = 1
	}
	return a
}

// Float returns a floating-point attribute.
func Float(key string, value float64) Attr { return Attr{Key: key, typ: TypeFloat, f: value} }

// Type returns the type of the value.
func (a Attr) Type() AttrType { return a.typ }

// Str returns the value of a string attribute, "" for another type.
func (a Attr) Str() string { return a.s }

// Int64 returns the value of an integer attribute, 0 for another type.
func (a Attr) Int64() int64 {
	if a.typ != TypeInt {
		return 0
	}
	return a.i
}

// IsTrue returns the value of a boolean attribute, false for another type.
func (a Attr) IsTrue() bool { return a.typ == TypeBool && a.i == 1 }

// Float64 returns the value of a floating-point attribute, 0 for another type.
func (a Attr) Float64() float64 { return a.f }

// limited returns the attribute with its string value cut to the limit of its key.
func (a Attr) limited() Attr {
	if a.typ != TypeString {
		return a
	}
	limit := maxValue
	if a.Key == AttrQueryText {
		limit = maxQueryText
	}
	a.s = cut(a.s, limit)
	return a
}

// cut returns s cut to at most limit bytes, on a character boundary.
func cut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// setAttrs adds attrs to list, replacing a key already there, up to the limit; it returns the list
// and how many were dropped.
func setAttrs(list, attrs []Attr) ([]Attr, int) {
	dropped := 0
next:
	for _, a := range attrs {
		if a.Key == "" {
			continue
		}
		a = a.limited()
		for i := range list {
			if list[i].Key == a.Key {
				list[i] = a
				continue next
			}
		}
		if len(list) >= maxAttrs {
			dropped++
			continue
		}
		list = append(list, a)
	}
	return list, dropped
}

// Kind says which side of a hop a span is.
type Kind uint8

// The span kinds.
const (
	Internal Kind = iota
	Server
	Client
	Producer
	Consumer
)

// String returns the kind's name in the contract: INTERNAL, SERVER, CLIENT, PRODUCER, CONSUMER.
func (k Kind) String() string {
	switch k {
	case Server:
		return "SERVER"
	case Client:
		return "CLIENT"
	case Producer:
		return "PRODUCER"
	case Consumer:
		return "CONSUMER"
	case Internal:
		return "INTERNAL"
	default:
		return "INTERNAL"
	}
}

// Status is a span's outcome: unset, or an error. Expected outcomes (a 4xx, a business rule, a
// nack) are attributes, not errors.
type Status uint8

// The span statuses.
const (
	Unset Status = iota
	Error
)

// Event is something that happened at one instant inside a span.
type Event struct {
	Name  string
	Time  time.Time
	Attrs []Attr
}

// Link names a span of another trace that this span follows from.
type Link struct {
	TraceID ID
	SpanID  SpanID
}

// SpanData is a finished span, as the sink and an exporter see it.
type SpanData struct {
	TraceID ID
	SpanID  SpanID
	// Parent is the parent's span id; the zero id for the root of a trace.
	Parent SpanID
	// State is the trace's tracestate, "" when there is none.
	State string
	Name  string
	Kind  Kind
	Start time.Time
	End   time.Time
	Attrs []Attr
	// Events and Links are nil when the span has none.
	Events []Event
	Links  []Link
	Status Status
	// Message is the error's message when Status is [Error], cut to 200 characters.
	Message string
	// DroppedAttrs and DroppedEvents count what went over the limits.
	DroppedAttrs, DroppedEvents int
}
