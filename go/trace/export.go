package trace

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Exporter sends kept spans somewhere. The framework's own is [OTLP]; an application may pass
// another in code (tracing contract section 8).
type Exporter interface {
	// Export sends one batch. An error makes the queue try again, twice, and then drop the batch.
	Export(ctx context.Context, spans []SpanData) error
	// Shutdown releases what the exporter holds, after the last Export.
	Shutdown(ctx context.Context) error
}

// The results a [Queue] counts: the label of fw_tracing_spans_total.
const (
	ResultExported     = "exported"
	ResultDroppedQueue = "dropped_queue"
	ResultDroppedSend  = "dropped_send"
)

// The defaults of the tracing contract, section 8.
const (
	DefaultQueueSize     = 2048
	DefaultBatchSize     = 512
	DefaultInterval      = 5 * time.Second
	DefaultExportTimeout = 10 * time.Second
	defaultBackoff       = 500 * time.Millisecond
	sendRetries          = 2
	failingAfter         = 3
)

// QueueOptions configures a [Queue].
type QueueOptions struct {
	// Exporter receives the batches (required).
	Exporter Exporter
	// Now is the clock (required); it times the exports.
	Now func() time.Time
	// Size is how many spans wait at most; 0 for [DefaultQueueSize]. More are dropped and counted.
	Size int
	// BatchSize is the most spans one export carries; 0 for [DefaultBatchSize].
	BatchSize int
	// Interval is how often waiting spans are sent when no batch fills; 0 for [DefaultInterval].
	Interval time.Duration
	// ExportTimeout bounds one export; 0 for [DefaultExportTimeout].
	ExportTimeout time.Duration
	// Backoff is the wait before the first retry, doubled for the second; 0 for half a second.
	Backoff time.Duration
	// Counted is told how many spans had each result (metrics); nil for nobody.
	Counted func(result string, spans int)
	// Timed is told how long each export took (metrics); nil for nobody.
	Timed func(time.Duration)
	// Logger receives a warning for each batch that was dropped; nil for none.
	Logger *slog.Logger
}

// Queue stands between the tracer and an exporter: [Queue.Keep] is the tracer's sink and never
// blocks, [Queue.Run] sends batches, [Queue.Close] sends what is left at shutdown.
type Queue struct {
	o    QueueOptions
	wake chan struct{}

	mu     sync.Mutex
	buf    []SpanData
	closed bool

	sending sync.Mutex // one drain at a time
	fails   atomic.Int32
}

// NewQueue returns a queue, or an error naming the option that is wrong.
func NewQueue(o QueueOptions) (*Queue, error) {
	switch {
	case o.Exporter == nil:
		return nil, errors.New("trace: QueueOptions.Exporter is required")
	case o.Now == nil:
		return nil, errors.New("trace: QueueOptions.Now is required")
	case o.Size < 0 || o.BatchSize < 0 || o.Interval < 0 || o.ExportTimeout < 0 || o.Backoff < 0:
		return nil, errors.New("trace: QueueOptions sizes and durations must not be negative")
	}
	for _, d := range []struct {
		v   *int
		def int
	}{{&o.Size, DefaultQueueSize}, {&o.BatchSize, DefaultBatchSize}} {
		if *d.v == 0 {
			*d.v = d.def
		}
	}
	for _, d := range []struct {
		v   *time.Duration
		def time.Duration
	}{{&o.Interval, DefaultInterval}, {&o.ExportTimeout, DefaultExportTimeout}, {&o.Backoff, defaultBackoff}} {
		if *d.v == 0 {
			*d.v = d.def
		}
	}
	return &Queue{o: o, wake: make(chan struct{}, 1)}, nil
}

// Keep queues the spans of a kept part. It never blocks: what does not fit is dropped and counted,
// as is everything after [Queue.Close].
func (q *Queue) Keep(spans []SpanData) {
	q.mu.Lock()
	fit := 0
	if !q.closed {
		fit = min(len(spans), q.o.Size-len(q.buf))
		q.buf = append(q.buf, spans[:fit]...)
	}
	full := len(q.buf) >= q.o.BatchSize
	q.mu.Unlock()
	q.count(ResultDroppedQueue, len(spans)-fit)
	if full {
		select {
		case q.wake <- struct{}{}:
		default:
		}
	}
}

// Run sends batches every interval, and sooner when one fills, until ctx is done. A batch being
// sent when ctx ends is still sent. It does not send what is left: [Queue.Close] does.
func (q *Queue) Run(ctx context.Context) {
	ticker := time.NewTicker(q.o.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-q.wake:
		}
		q.drain(context.WithoutCancel(ctx))
	}
}

// Flush sends everything that waits, within ctx.
func (q *Queue) Flush(ctx context.Context) { q.drain(ctx) }

// Close sends everything that waits, within ctx, refuses what comes later and shuts the exporter
// down. What cannot be sent in time is dropped and counted.
func (q *Queue) Close(ctx context.Context) error {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.drain(ctx)
	return q.o.Exporter.Shutdown(ctx)
}

// Failing reports whether the last three batches in a row could not be sent: the tracing health
// check is down.
func (q *Queue) Failing() bool { return q.fails.Load() >= failingAfter }

func (q *Queue) take() []SpanData {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := min(len(q.buf), q.o.BatchSize)
	if n == 0 {
		return nil
	}
	batch := q.buf[:n:n]
	q.buf = q.buf[n:]
	if len(q.buf) == 0 {
		q.buf = nil
	}
	return batch
}

func (q *Queue) drain(ctx context.Context) {
	q.sending.Lock()
	defer q.sending.Unlock()
	for batch := q.take(); len(batch) > 0; batch = q.take() {
		q.send(ctx, batch)
	}
}

// send exports one batch, trying again twice with a doubling wait, and then drops it.
func (q *Queue) send(ctx context.Context, batch []SpanData) {
	var err error
	for attempt := 0; ; attempt++ {
		start := q.o.Now()
		c, cancel := context.WithTimeout(ctx, q.o.ExportTimeout)
		err = q.o.Exporter.Export(c, batch)
		cancel()
		if q.o.Timed != nil {
			q.o.Timed(q.o.Now().Sub(start))
		}
		if err == nil {
			q.fails.Store(0)
			q.count(ResultExported, len(batch))
			return
		}
		if attempt == sendRetries || !wait(ctx, q.o.Backoff<<attempt) {
			break
		}
	}
	q.fails.Add(1)
	q.count(ResultDroppedSend, len(batch))
	if q.o.Logger != nil {
		q.o.Logger.WarnContext(ctx, "spans could not be exported and were dropped", slog.Int("spans", len(batch)), slog.String("error", err.Error()))
	}
}

func (q *Queue) count(result string, n int) {
	if n > 0 && q.o.Counted != nil {
		q.o.Counted(result, n)
	}
}

// wait waits for d; false when ctx ended first.
func wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
