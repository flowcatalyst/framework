package trace

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// The defaults of the tracing contract, section 7.
const (
	DefaultMaxSpans   = 512
	DefaultMaxPartAge = 10 * time.Minute
)

// KeepReason says why a local part was kept, or that it was not.
type KeepReason uint32

// The reasons, weakest first. The first four are known while the part runs and set the sampled
// flag it writes; [KeptSlow] and [KeptError] are known only when it ends.
const (
	KeptNo      KeepReason = iota // not kept
	KeptShare                     // the trace id falls inside the share
	KeptCaller                    // a verified caller is keeping the trace
	KeptAsked                     // the caller asked and holds the permission
	KeptCapture                   // an operator switched capturing on for the client
	KeptSlow                      // the root lasted at least the slow threshold
	KeptError                     // a span in the part is an error
)

// String returns the reason as the label of fw_tracing_parts_total.
func (r KeepReason) String() string {
	switch r {
	case KeptShare:
		return "share"
	case KeptCaller:
		return "caller"
	case KeptAsked:
		return "asked"
	case KeptCapture:
		return "capture"
	case KeptSlow:
		return "slow"
	case KeptError:
		return "error"
	case KeptNo:
		return "no"
	default:
		return "no"
	}
}

// Decision is what was decided for a local part, or for a group of its spans when the part
// outlived the age limit.
type Decision struct {
	Reason KeepReason
	// Spans is how many spans the decision covers; Dropped how many more went over the part's limit.
	Spans, Dropped int
}

// Options configures a [Tracer].
type Options struct {
	// Now is the clock (required): the application's injected clock.
	Now func() time.Time
	// IDs makes the ids; nil for a generator seeded from the system's random source.
	IDs *IDs
	// Sink receives the spans of each kept part, in the order they ended, and must not block.
	// Nil: nothing is recorded; ids are still made and propagated.
	Sink func(spans []SpanData)
	// Ratio is the share of traces kept whatever happens in them, 0 to 1.
	Ratio float64
	// SlowThreshold keeps a part whose root lasted at least this long; 0 turns the rule off.
	SlowThreshold time.Duration
	// MaxSpans is the most spans one part holds; 0 for [DefaultMaxSpans].
	MaxSpans int
	// MaxPartAge is how long a part is held before it is decided on what it holds; 0 for
	// [DefaultMaxPartAge].
	MaxPartAge time.Duration
	// Decided is told of every decision (metrics); nil for nobody. It must not block.
	Decided func(Decision)
	// Logger receives the warning about a span left open when its parent ended; nil for none.
	Logger *slog.Logger
}

// Tracer starts the roots of an application's local parts. Safe for concurrent use. A nil Tracer
// starts spans that do nothing.
type Tracer struct {
	now        func() time.Time
	ids        *IDs
	sink       func([]SpanData)
	decided    func(Decision)
	logger     *slog.Logger
	share      uint64 // a trace is in the share when the low 63 bits of its id are below this
	all        bool
	slow       time.Duration
	maxSpans   int
	maxPartAge time.Duration
	warned     sync.Map // span name -> struct{}: left open, already logged
}

// New returns a tracer, or an error naming the option that is wrong.
func New(o Options) (*Tracer, error) {
	switch {
	case o.Now == nil:
		return nil, errors.New("trace: Options.Now is required")
	case !(o.Ratio >= 0 && o.Ratio <= 1):
		return nil, errors.New("trace: Options.Ratio must be between 0 and 1")
	case o.SlowThreshold < 0:
		return nil, errors.New("trace: Options.SlowThreshold must not be negative")
	case o.MaxSpans < 0:
		return nil, errors.New("trace: Options.MaxSpans must not be negative")
	case o.MaxPartAge < 0:
		return nil, errors.New("trace: Options.MaxPartAge must not be negative")
	}
	t := &Tracer{
		now: o.Now, ids: o.IDs, sink: o.Sink, decided: o.Decided, logger: o.Logger,
		all: o.Ratio >= 1, share: uint64(o.Ratio * (1 << 63)),
		slow: o.SlowThreshold, maxSpans: o.MaxSpans, maxPartAge: o.MaxPartAge,
	}
	if t.ids == nil {
		t.ids = NewIDs()
	}
	if t.maxSpans == 0 {
		t.maxSpans = DefaultMaxSpans
	}
	if t.maxPartAge == 0 {
		t.maxPartAge = DefaultMaxPartAge
	}
	return t, nil
}

// InShare reports whether a trace is kept by the share alone. It is a function of the trace id and
// the ratio, so every process with the same ratio answers the same for one trace.
func (t *Tracer) InShare(id ID) bool {
	return t.all || binary.BigEndian.Uint64(id[8:])>>1 < t.share
}

type rootConfig struct {
	parent   SpanContext
	link     SpanContext
	verified bool
	attrs    []Attr
}

// RootOption says where a root comes from.
type RootOption func(*rootConfig)

// ChildOf continues the caller's trace: the root is a child of the caller's span. verified says the
// application verified the caller (a signed delivery, a platform service token); only then is the
// caller's sampled flag honoured. An invalid context starts a new trace.
func ChildOf(caller SpanContext, verified bool) RootOption {
	return func(c *rootConfig) { c.parent, c.verified, c.link = caller, verified, SpanContext{} }
}

// LinkedTo starts a new trace whose root links to the producer's span: for a delivery that arrives
// long after its row was written. verified is as for [ChildOf].
func LinkedTo(producer SpanContext, verified bool) RootOption {
	return func(c *rootConfig) { c.link, c.verified, c.parent = producer, verified, SpanContext{} }
}

// WithAttrs sets attributes on the root when it starts.
func WithAttrs(attrs ...Attr) RootOption {
	return func(c *rootConfig) { c.attrs = append(c.attrs, attrs...) }
}

// Root starts a local part: a request, a delivery, a firing, a loop run. The returned context
// carries the root as the active span. Whatever span ctx already carries is not the parent: use
// [StartKind] for a span inside a part.
func (t *Tracer) Root(ctx context.Context, kind Kind, name string, opts ...RootOption) (context.Context, *Span) {
	if t == nil {
		return ctx, noop
	}
	var c rootConfig
	for _, o := range opts {
		o(&c)
	}
	p := &part{tracer: t, recording: t.sink != nil}
	var parent SpanID
	if c.parent.IsValid() {
		p.traceID, p.state, parent = c.parent.TraceID, c.parent.State, c.parent.SpanID
	} else {
		p.traceID = t.ids.TraceID()
	}
	switch from := c.parent.Sampled || c.link.Sampled; {
	case from && c.verified:
		p.mark.Store(uint32(KeptCaller))
	case t.InShare(p.traceID):
		p.mark.Store(uint32(KeptShare))
	}
	s := &Span{part: p, root: true, id: t.ids.SpanID()}
	if !p.recording {
		return withSpan(ctx, s), s
	}
	now := t.now()
	p.groupStart = now
	p.open = map[*Span]struct{}{s: {}}
	s.live = true
	s.data = SpanData{TraceID: p.traceID, SpanID: s.id, Parent: parent, State: p.state, Name: name, Kind: kind, Start: now}
	if c.link.IsValid() {
		s.data.Links = []Link{{TraceID: c.link.TraceID, SpanID: c.link.SpanID}}
	}
	s.data.Attrs, s.data.DroppedAttrs = setAttrs(nil, c.attrs)
	return withSpan(ctx, s), s
}

// part is the spans one process makes for one trace under one root.
type part struct {
	tracer    *Tracer
	recording bool
	traceID   ID
	state     string
	mark      atomic.Uint32 // the strongest reason known while the part runs, a KeepReason
	stream    atomic.Bool   // the part is a stream: its length is not slowness

	mu         sync.Mutex
	open       map[*Span]struct{}
	spans      []SpanData // ended, not yet decided
	dropped    int
	failed     bool
	closed     bool // the root ended
	groupStart time.Time
}

// raise sets the part's mark to r when r is stronger.
func (p *part) raise(r KeepReason) {
	for {
		old := p.mark.Load()
		if uint32(r) <= old || p.mark.CompareAndSwap(old, uint32(r)) {
			return
		}
	}
}

// finishLocked ends s at now: it leaves the open set and its data joins the part's spans, unless
// the part is full. The root is always held.
func (p *part) finishLocked(s *Span, now time.Time) {
	delete(p.open, s)
	s.live = false
	s.data.End = now
	if s.root && p.dropped > 0 {
		s.data.Attrs, _ = setAttrs(s.data.Attrs, []Attr{Bool(AttrTruncated, true)})
	}
	if !s.root && len(p.spans) >= p.tracer.maxSpans {
		p.dropped++
		return
	}
	p.spans = append(p.spans, s.data)
}

// endLocked ends s and, first, every span still open beneath it; it returns their names.
func (p *part) endLocked(s *Span, now time.Time) []string {
	var left []string
	for o := range p.open {
		if o != s && o.under(s) {
			left = append(left, o.data.Name)
			p.finishLocked(o, now)
		}
	}
	p.finishLocked(s, now)
	return left
}

// takeLocked decides the spans held so far and empties the part of them.
func (p *part) takeLocked(reason KeepReason) (Decision, []SpanData) {
	d := Decision{Reason: reason, Spans: len(p.spans), Dropped: p.dropped}
	spans := p.spans
	p.spans, p.dropped = nil, 0
	return d, spans
}

// reasonLocked is the keep rule: an error, then slowness (known only for the root), then the mark.
func (p *part) reasonLocked(rootLasted time.Duration, rootEnded bool) KeepReason {
	switch {
	case p.failed:
		return KeptError
	case rootEnded && p.tracer.slow > 0 && rootLasted >= p.tracer.slow && !p.stream.Load():
		return KeptSlow
	default:
		return KeepReason(p.mark.Load())
	}
}

// deliver hands a decision to the tracer's listeners, outside the part's lock.
func (t *Tracer) deliver(d Decision, spans []SpanData, left []string) {
	for _, name := range left {
		if _, seen := t.warned.LoadOrStore(name, struct{}{}); !seen && t.logger != nil {
			t.logger.Warn("a span was still open when its parent ended; it was ended with it", slog.String("span", name))
		}
	}
	if d.Spans == 0 && d.Dropped == 0 {
		return
	}
	if t.decided != nil {
		t.decided(d)
	}
	if d.Reason != KeptNo && len(spans) > 0 {
		t.sink(spans)
	}
}
