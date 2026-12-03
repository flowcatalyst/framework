// Package trace is the framework's tracing core (tracing contract, docs/contracts/tracing.md): trace
// and span ids, the W3C Trace Context wire format, spans, and the rule for which of them are kept.
//
// There is no global tracer. An application has one [Tracer], built in the build phase; the active
// span travels in the request's context.Context, and [Start] on a context without one returns a
// span that does nothing, so library code may call it unconditionally.
//
// The spans one process makes for one trace under one root are a local part. A part is recorded in
// memory and decided when its root ends: it is kept when it failed, when it was slow, when its trace
// id falls inside the share, or when someone asked for it (section 7). Kept spans go to the
// tracer's sink; the rest are dropped.
//
// The package depends on the standard library and on errlog, which depends on nothing else.
package trace
