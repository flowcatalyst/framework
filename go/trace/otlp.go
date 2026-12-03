package trace

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
)

const (
	otlpPath  = "/v1/traces"
	otlpScope = "github.com/flowcatalyst/framework"
)

// OTLPOptions configures the framework's own exporter.
type OTLPOptions struct {
	// Endpoint is the collector's absolute http or https URL; /v1/traces is used when it has no
	// path. It carries no user, password, query or fragment.
	Endpoint string
	// Headers are sent with every export, for a collector that wants a key. They are a secret.
	Headers map[string]string
	// Resource says what sends the spans: service.name, service.version,
	// deployment.environment.name, service.instance.id.
	Resource []Attr
	// Client makes the calls; nil for one of its own.
	Client *http.Client
}

// OTLP exports spans as OTLP over HTTP with JSON, on the standard library. Its own calls are not
// traced.
type OTLP struct {
	url      string
	headers  map[string]string
	resource []Attr
	client   *http.Client
}

// NewOTLP returns the exporter, or an error saying what is wrong with the endpoint. The error
// never repeats the endpoint, which a deployment may have put a key in.
func NewOTLP(o OTLPOptions) (*OTLP, error) {
	u, err := url.Parse(o.Endpoint)
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https"):
		return nil, errors.New("trace: the OTLP endpoint must be an absolute http or https URL")
	case u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return nil, errors.New("trace: the OTLP endpoint must carry no user, query or fragment")
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = otlpPath
	}
	e := &OTLP{url: u.String(), headers: o.Headers, resource: slices.Clone(o.Resource), client: o.Client}
	if e.client == nil {
		e.client = &http.Client{Timeout: DefaultExportTimeout}
	}
	return e, nil
}

// Export sends one batch. Any answer but a 2xx is an error that says the status and nothing else.
func (e *OTLP) Export(ctx context.Context, spans []SpanData) error {
	if len(spans) == 0 {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(EncodeOTLP(e.resource, spans)))
	if err != nil {
		return errors.New("trace: the OTLP request could not be built")
	}
	for k, v := range e.headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := e.client.Do(req)
	if err != nil {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err // without the URL
		}
		return fmt.Errorf("trace: the collector could not be reached: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("trace: the collector answered %d", res.StatusCode)
	}
	return nil
}

// Shutdown closes the exporter's idle connections.
func (e *OTLP) Shutdown(context.Context) error {
	e.client.CloseIdleConnections()
	return nil
}

// EncodeOTLP returns the body of an OTLP trace export in JSON: one resource, one scope, the spans
// in the order given. The bytes are fixed for an input, so they can be pinned by a vector.
func EncodeOTLP(resource []Attr, spans []SpanData) []byte {
	b := make([]byte, 0, 256+512*len(spans))
	b = append(b, `{"resourceSpans":[{"resource":{"attributes":`...)
	b = appendAttrs(b, resource)
	b = append(b, `},"scopeSpans":[{"scope":{"name":`...)
	b = quote(b, otlpScope)
	b = append(b, `},"spans":[`...)
	for i := range spans {
		if i > 0 {
			b = append(b, ',')
		}
		b = appendSpan(b, &spans[i])
	}
	return append(b, `]}]}]}`...)
}

func appendSpan(b []byte, s *SpanData) []byte {
	b = append(b, `{"traceId":"`...)
	b = append(b, s.TraceID.String()...)
	b = append(b, `","spanId":"`...)
	b = append(b, s.SpanID.String()...)
	b = append(b, '"')
	if !s.Parent.IsZero() {
		b = append(b, `,"parentSpanId":"`...)
		b = append(b, s.Parent.String()...)
		b = append(b, '"')
	}
	if s.State != "" {
		b = append(b, `,"traceState":`...)
		b = quote(b, s.State)
	}
	b = append(b, `,"name":`...)
	b = quote(b, s.Name)
	b = append(b, `,"kind":`...)
	b = strconv.AppendInt(b, int64(s.Kind)+1, 10) // OTLP: 1 INTERNAL, 2 SERVER, 3 CLIENT, 4 PRODUCER, 5 CONSUMER
	b = append(b, `,"startTimeUnixNano":`...)
	b = appendNanos(b, s.Start)
	b = append(b, `,"endTimeUnixNano":`...)
	b = appendNanos(b, s.End)
	if len(s.Attrs) > 0 {
		b = append(b, `,"attributes":`...)
		b = appendAttrs(b, s.Attrs)
	}
	if s.DroppedAttrs > 0 {
		b = append(b, `,"droppedAttributesCount":`...)
		b = strconv.AppendInt(b, int64(s.DroppedAttrs), 10)
	}
	if len(s.Events) > 0 {
		b = append(b, `,"events":[`...)
		for i, e := range s.Events {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, `{"timeUnixNano":`...)
			b = appendNanos(b, e.Time)
			b = append(b, `,"name":`...)
			b = quote(b, e.Name)
			if len(e.Attrs) > 0 {
				b = append(b, `,"attributes":`...)
				b = appendAttrs(b, e.Attrs)
			}
			b = append(b, '}')
		}
		b = append(b, ']')
	}
	if s.DroppedEvents > 0 {
		b = append(b, `,"droppedEventsCount":`...)
		b = strconv.AppendInt(b, int64(s.DroppedEvents), 10)
	}
	if len(s.Links) > 0 {
		b = append(b, `,"links":[`...)
		for i, l := range s.Links {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, `{"traceId":"`...)
			b = append(b, l.TraceID.String()...)
			b = append(b, `","spanId":"`...)
			b = append(b, l.SpanID.String()...)
			b = append(b, `"}`...)
		}
		b = append(b, ']')
	}
	if s.Status == Error {
		b = append(b, `,"status":{"code":2`...) // OTLP: 2 is ERROR
		if s.Message != "" {
			b = append(b, `,"message":`...)
			b = quote(b, s.Message)
		}
		b = append(b, '}')
	}
	return append(b, '}')
}

func appendAttrs(b []byte, attrs []Attr) []byte {
	b = append(b, '[')
	for i, a := range attrs {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, `{"key":`...)
		b = quote(b, a.Key)
		b = append(b, `,"value":{`...)
		switch a.typ {
		case TypeString:
			b = append(b, `"stringValue":`...)
			b = quote(b, a.s)
		case TypeInt:
			b = append(b, `"intValue":"`...) // a 64-bit integer is a string in OTLP's JSON
			b = strconv.AppendInt(b, a.i, 10)
			b = append(b, '"')
		case TypeBool:
			b = append(b, `"boolValue":`...)
			b = strconv.AppendBool(b, a.i == 1)
		case TypeFloat:
			b = append(b, `"doubleValue":`...)
			b = appendFloat(b, a.f)
		}
		b = append(b, `}}`...)
	}
	return append(b, ']')
}

// appendFloat writes a number, or the string form the protobuf JSON mapping gives a value JSON has
// no number for.
func appendFloat(b []byte, f float64) []byte {
	switch {
	case math.IsNaN(f):
		return append(b, `"NaN"`...)
	case math.IsInf(f, 1):
		return append(b, `"Infinity"`...)
	case math.IsInf(f, -1):
		return append(b, `"-Infinity"`...)
	default:
		return strconv.AppendFloat(b, f, 'g', -1, 64)
	}
}

// appendNanos writes an instant as nanoseconds since 1970, a string in OTLP's JSON.
func appendNanos(b []byte, t time.Time) []byte {
	b = append(b, '"')
	b = strconv.AppendInt(b, t.UnixNano(), 10)
	return append(b, '"')
}

func quote(b []byte, s string) []byte {
	out, err := jsontext.AppendQuote(b, s)
	if err != nil { // invalid UTF-8: write what can be written
		out, _ = jsontext.AppendQuote(b, string([]rune(s)))
	}
	return out
}
