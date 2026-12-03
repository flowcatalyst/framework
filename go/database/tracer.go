package database

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flowcatalyst/framework/go/fw"
	"github.com/flowcatalyst/framework/go/metrics"
	"github.com/flowcatalyst/framework/go/trace"
)

// tracer times every statement of one instance and, with tracing.database on, makes a CLIENT span
// for it beneath the active span (tracing contract sections 6.4 and 10). It is pgx's query tracer
// and pgxpool's acquire and release tracer.
type tracer struct {
	database string
	clock    fw.Clock
	spans    bool

	durations *metrics.Timer   // {database, query}
	failures  *metrics.Counter // {database, query}
	conns     *metrics.Gauge   // {database, state}
	waits     *metrics.Timer   // {database}
}

func newTracer(b *fw.Boot, name string) (*tracer, error) {
	m := b.Metrics()
	durations, err := m.Timer("fw_db_query_duration_seconds",
		"Time a statement took, by instance and query: a generated query's name, or the statement's first keyword.", "database", "query")
	if err != nil {
		return nil, err
	}
	failures, err := m.Counter("fw_db_query_errors_total",
		"Statements that failed for a reason other than cancellation, a retryable conflict or a constraint.", "database", "query")
	if err != nil {
		return nil, err
	}
	conns, err := m.Gauge("fw_db_pool_connections", "Connections of the pool by state: idle, in_use, max.", "database", "state")
	if err != nil {
		return nil, err
	}
	waits, err := m.Timer("fw_db_pool_wait_duration_seconds", "Time a caller waited for a connection from the pool.", "database")
	if err != nil {
		return nil, err
	}
	return &tracer{
		database: name, clock: b.Clock(), spans: b.TraceStatements(),
		durations: durations, failures: failures, conns: conns, waits: waits,
	}, nil
}

type (
	queryKey   struct{}
	acquireKey struct{}
)

// statement is one statement between its start and its end.
type statement struct {
	name  string
	start time.Time
	span  *trace.Span
}

func (t *tracer) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	st := &statement{name: queryName(data.SQL), start: t.clock.Now()}
	if t.spans {
		// The text holds placeholders; the values bound to them (data.Args) are never recorded.
		attrs := []trace.Attr{
			trace.String("db.system.name", "postgresql"), trace.String("fw.db.instance", t.database),
			trace.String(trace.AttrQueryText, data.SQL),
		}
		if cfg := conn.Config(); cfg != nil {
			attrs = append(attrs, trace.String("db.namespace", cfg.Database), trace.String("server.address", cfg.Host))
		}
		ctx, st.span = trace.StartKind(ctx, trace.Client, "db "+st.name, attrs...)
	}
	return context.WithValue(ctx, queryKey{}, st)
}

func (t *tracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	st, ok := ctx.Value(queryKey{}).(*statement)
	if !ok || st == nil {
		return
	}
	t.durations.With(t.database, st.name).Record(t.clock.Now().Sub(st.start))
	failed, state := failure(data.Err)
	if failed {
		t.failures.With(t.database, st.name).Inc()
	}
	if st.span == nil {
		return
	}
	if state != "" {
		st.span.SetAttr(trace.String("db.response.status_code", state))
	}
	if failed {
		// A server's message can repeat a bound value ("invalid input syntax for type uuid: ..."), so
		// the span says the SQLSTATE and the error's type and nothing else.
		message := "statement failed"
		if state != "" {
			message = "SQLSTATE " + state
		}
		st.span.FailWith(message, data.Err)
	}
	st.span.End()
}

func (t *tracer) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	return context.WithValue(ctx, acquireKey{}, t.clock.Now())
}

func (t *tracer) TraceAcquireEnd(ctx context.Context, pool *pgxpool.Pool, _ pgxpool.TraceAcquireEndData) {
	if start, ok := ctx.Value(acquireKey{}).(time.Time); ok {
		t.waits.With(t.database).Record(t.clock.Now().Sub(start))
	}
	t.observe(pool)
}

func (t *tracer) TraceRelease(pool *pgxpool.Pool, _ pgxpool.TraceReleaseData) { t.observe(pool) }

func (t *tracer) observe(pool *pgxpool.Pool) {
	s := pool.Stat()
	t.conns.With(t.database, "idle").Set(float64(s.IdleConns()))
	t.conns.With(t.database, "in_use").Set(float64(s.AcquiredConns()))
	t.conns.With(t.database, "max").Set(float64(s.MaxConns()))
}

// failure says whether a statement's error is a failure, and its SQLSTATE when the server gave
// one. Not failures: no error, a cancelled caller, a conflict the runner retries (class 40) and a
// constraint the caller decides on (class 23): those are outcomes (tracing contract section 6.3).
func failure(err error) (failed bool, sqlstate string) {
	if err == nil {
		return false, ""
	}
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok {
		return !strings.HasPrefix(pg.Code, "40") && !strings.HasPrefix(pg.Code, "23"), pg.Code
	}
	return !errors.Is(err, context.Canceled), ""
}

// keywords are the first words a statement is named by when it has no generated name: a fixed
// set, so that the name is safe as a metric label.
var keywords = map[string]bool{
	"SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true, "WITH": true, "MERGE": true,
	"BEGIN": true, "COMMIT": true, "ROLLBACK": true, "SAVEPOINT": true, "RELEASE": true, "START": true,
	"SET": true, "SHOW": true, "RESET": true, "LOCK": true, "COPY": true, "CALL": true, "DO": true,
	"CREATE": true, "ALTER": true, "DROP": true, "TRUNCATE": true, "COMMENT": true, "GRANT": true, "REVOKE": true,
	"LISTEN": true, "UNLISTEN": true, "NOTIFY": true, "EXPLAIN": true, "ANALYZE": true, "VACUUM": true,
	"PREPARE": true, "EXECUTE": true, "DEALLOCATE": true, "DECLARE": true, "FETCH": true, "CLOSE": true, "VALUES": true,
}

const (
	namePrefix = "-- name: "
	otherQuery = "OTHER"
)

// queryName names a statement: the name in the "-- name: X :kind" comment a generated query starts
// with (sqlc writes it), else the statement's first keyword, else OTHER.
func queryName(sql string) string {
	s := strings.TrimLeft(sql, " \t\r\n")
	if rest, ok := strings.CutPrefix(s, namePrefix); ok {
		end := strings.IndexAny(rest, " \t\r\n")
		if end < 0 {
			end = len(rest)
		}
		if name := rest[:end]; validQueryName(name) {
			return name
		}
		return otherQuery
	}
	end := 0
	for end < len(s) && end < 16 && isLetter(s[end]) {
		end++
	}
	if word := strings.ToUpper(s[:end]); keywords[word] {
		return word
	}
	return otherQuery
}

func validQueryName(name string) bool {
	if name == "" || len(name) > 100 {
		return false
	}
	for i := range len(name) {
		if c := name[i]; !isLetter(c) && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
