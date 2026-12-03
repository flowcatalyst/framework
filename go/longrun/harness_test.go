package longrun_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flowcatalyst/framework/go/database"
	"github.com/flowcatalyst/framework/go/event"
	"github.com/flowcatalyst/framework/go/fw"
	"github.com/flowcatalyst/framework/go/fwtest"
	"github.com/flowcatalyst/framework/go/httpfw"
	"github.com/flowcatalyst/framework/go/httpfw/openapi"
	"github.com/flowcatalyst/framework/go/longrun"
	"github.com/flowcatalyst/framework/go/longrun/longruntest"
	"github.com/flowcatalyst/framework/go/objectstore"
	"github.com/flowcatalyst/framework/go/partitions"
	"github.com/flowcatalyst/framework/go/push"
	"github.com/flowcatalyst/framework/go/usecase"
)

func TestMain(m *testing.M) {
	fwtest.Main(m, fwtest.Template(func(ctx context.Context, url string) error {
		db, err := database.Open(ctx, "main", url)
		if err != nil {
			return err
		}
		defer db.Close()
		if err := database.ApplyMigrations(ctx, db, []fw.MigrationSet{
			{Module: usecase.OutboxModuleID, Files: usecase.OutboxMigrations()},
			{Module: partitions.ModuleID, Files: partitions.Migrations()},
			{Module: longrun.ModuleID, Files: longrun.Migrations()},
		}, slog.New(slog.DiscardHandler)); err != nil {
			return err
		}
		// the application's own table: what a step of the export writes
		_, err = db.Pool().Exec(ctx, `CREATE TABLE exported_pages (run text NOT NULL, client_id text NOT NULL, page int NOT NULL, PRIMARY KEY (run, page))`)
		return err
	}))
}

var t0 = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

// ---- the application: an export in pages, and a report in one step ------------------------------

// ExportParams is what an export was asked to do.
type ExportParams struct {
	Pages int `json:"pages"`
}

// ExportCheckpoint is where an export is: the next page, and the rows written so far.
type ExportCheckpoint struct {
	Page int `json:"page"`
	Rows int `json:"rows"`
}

// ExportResult is what a finished export says.
type ExportResult struct {
	Rows int `json:"rows"`
}

// OrdersExport is the kind: at most two exports per client at once, half an hour each, and a step
// that fails three times in a row fails the export.
var OrdersExport = longrun.NewKind[ExportParams, ExportCheckpoint, ExportResult]("orders-export",
	longrun.MaxActive(2), longrun.TimeLimit(30*time.Minute), longrun.StepAttempts(3))

const rowsPerPage = 100

// exportPage is one step of the export: it writes one page in the step's transaction, so the page
// and the checkpoint that says it is done commit together, and says whether there is more.
func exportPage(ctx context.Context, cx fw.Context, s *longrun.Step[ExportParams, ExportCheckpoint, ExportResult]) (longrun.Outcome[ExportCheckpoint, ExportResult], error) {
	page := s.Checkpoint.Page
	if _, err := s.Tx.Conn().Exec(ctx, "INSERT INTO exported_pages (run, client_id, page) VALUES ($1, $2, $3)",
		s.Run, cx.Client().String(), page); err != nil {
		return longrun.Outcome[ExportCheckpoint, ExportResult]{}, err
	}
	next := ExportCheckpoint{Page: page + 1, Rows: s.Checkpoint.Rows + rowsPerPage}
	if next.Page >= s.Params.Pages {
		return s.Done(ExportResult{Rows: next.Rows}), nil
	}
	return s.Continue(next, longrun.Progress{Done: int64(next.Page), Total: int64(s.Params.Pages)}), nil
}

// ExportRequested is the event of the use case that starts an export.
type ExportRequested struct {
	Meta event.Metadata `json:"-"`
	Run  string         `json:"run"`
}

// Metadata implements event.Event.
func (e ExportRequested) Metadata() event.Metadata { return e.Meta }

// RequestExport is the command.
type RequestExport struct {
	Pages int
}

type requestExport struct {
	runs   *longrun.Runs
	events *event.Factory
}

func (requestExport) Name() usecase.Name { return usecase.MustName("request-orders-export") }

func (requestExport) Validate(_ context.Context, _ fw.Context, cmd RequestExport) error {
	if cmd.Pages < 1 {
		return usecase.Validation(usecase.MustErrorCode("PAGES_INVALID"), "An export has at least one page.")
	}
	return nil
}

func (requestExport) Authorize(context.Context, fw.Context, usecase.Valid[RequestExport]) (usecase.Grant, error) {
	return usecase.Public(), nil
}

func (u requestExport) Execute(_ context.Context, cx fw.Context, a usecase.Authorized[RequestExport], _ *database.DB) (*usecase.Plan[ExportRequested], error) {
	started, err := longrun.Start(u.runs, cx, OrdersExport, ExportParams{Pages: a.Command().Pages})
	if err != nil {
		return nil, err
	}
	requested := ExportRequested{
		Meta: u.events.Metadata(cx, event.MustType("orders:reporting:export:requested"), started.ID()),
		Run:  started.ID(),
	}
	return usecase.NewPlan(requested, started.Step()), nil
}

// StartExportOp is the application's own route: it answers 202 and where the run is.
var StartExportOp = httpfw.PostNoBody[longrun.RunView]("/api/orders/exports").
	ID("startOrdersExport").Summary("Export the client's orders").Tag("orders").
	Query(exportPages).Status(http.StatusAccepted).RequiresContext().
	Error(409, "LONG_RUN_LIMIT", "too many exports are already in progress").Build()

var exportPages = httpfw.Query[int32]("pages").Default(3)

// ReportParams, ReportCheckpoint and ReportResult are the types of the report, a run of one step
// whose result is a file.
type ReportParams struct {
	Title  string `json:"title"`
	Reject bool   `json:"reject,omitzero"`
	Huge   bool   `json:"huge,omitzero"`
}

type ReportCheckpoint struct {
	Filler string `json:"filler,omitzero"`
}

type ReportResult struct {
	Lines int `json:"lines"`
}

var OrdersReport = longrun.NewKind[ReportParams, ReportCheckpoint, ReportResult]("orders-report")

type reportWork struct{ stores *objectstore.Stores }

// step writes the report to the object store and ends the run with a reference to it. The key
// comes from the run's id, so writing it again when the step is repeated changes nothing.
func (w reportWork) step(ctx context.Context, _ fw.Context, s *longrun.Step[ReportParams, ReportCheckpoint, ReportResult]) (longrun.Outcome[ReportCheckpoint, ReportResult], error) {
	if s.Params.Reject {
		return s.Fail(usecase.MustErrorCode("REPORT_EMPTY"), "There are no orders to report on."), nil
	}
	if s.Params.Huge {
		return s.Continue(ReportCheckpoint{Filler: strings.Repeat("x", 4096)}, longrun.Progress{}), nil
	}
	store, err := w.stores.Get("reports")
	if err != nil {
		return longrun.Outcome[ReportCheckpoint, ReportResult]{}, err
	}
	content := []byte("order,total\n1,10.00\n2,12.50\n")
	key := longrun.ObjectKey(s.Run, "orders.csv")
	if err := store.PutObject(ctx, key, objectstore.Object{Content: content, ContentType: "text/csv"}); err != nil {
		return longrun.Outcome[ReportCheckpoint, ReportResult]{}, err
	}
	return s.DoneWithObject(ReportResult{Lines: 2}, longrun.Object{
		Store: "reports", Key: key, ContentType: "text/csv", FileName: "orders.csv", Bytes: int64(len(content)),
	}), nil
}

type ReportRequested struct {
	Meta event.Metadata `json:"-"`
	Run  string         `json:"run"`
}

func (e ReportRequested) Metadata() event.Metadata { return e.Meta }

type requestReport struct {
	runs   *longrun.Runs
	events *event.Factory
}

func (requestReport) Name() usecase.Name { return usecase.MustName("request-orders-report") }

func (requestReport) Validate(context.Context, fw.Context, ReportParams) error { return nil }

func (requestReport) Authorize(context.Context, fw.Context, usecase.Valid[ReportParams]) (usecase.Grant, error) {
	return usecase.Public(), nil
}

func (u requestReport) Execute(_ context.Context, cx fw.Context, a usecase.Authorized[ReportParams], _ *database.DB) (*usecase.Plan[ReportRequested], error) {
	started, err := longrun.Start(u.runs, cx, OrdersReport, a.Command())
	if err != nil {
		return nil, err
	}
	ev := ReportRequested{Meta: u.events.Metadata(cx, event.MustType("orders:reporting:report:requested"), started.ID()), Run: started.ID()}
	return usecase.NewPlan(ev, started.Step()), nil
}

// ---- the rig -------------------------------------------------------------------------------------

var (
	readAll   = fw.MustPermission("orders:admin:long-runs:read")
	cancelAll = fw.MustPermission("orders:admin:long-runs:cancel")
)

type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type rigOptions struct {
	env map[string]string
	// noTable leaves fw_long_runs out of the partition manager; noEndpoint leaves DeliverTo out
	noTable, noEndpoint bool
	// pushes builds the push module (push.driver=platform: a push is a PUSH row of the outbox)
	pushes bool
	// stepTakes is how far the clock moves during a step of the export
	stepTakes time.Duration
	declare   []longrun.DeclareOption
	// signedResults builds the module WithSignedResults
	signedResults bool
	// kinds replaces the registration of the two kinds
	kinds func(r *longrun.Runs, stores *objectstore.Stores) error
}

type rig struct {
	t        *testing.T
	db       *database.DB
	clock    *fwtest.Clock
	logs     *logBuf
	boot     *fw.Boot
	runs     *longrun.Runs
	web      *httpfw.Declared
	platform *longruntest.Platform
	stores   *objectstore.Stores
	handler  http.Handler
	export   *usecase.Defined[RequestExport, ExportRequested]
	report   *usecase.Defined[ReportParams, ReportRequested]

	mu        sync.Mutex
	stepTakes time.Duration
	before    func(ctx context.Context, s *longrun.Step[ExportParams, ExportCheckpoint, ExportResult]) error
}

// onStep sets what runs before each step of the export: an error fails the attempt.
func (r *rig) onStep(f func(ctx context.Context, s *longrun.Step[ExportParams, ExportCheckpoint, ExportResult]) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.before = f
}

// step is the export's step as the rig registers it: the hook, the real step, and the time it took.
func (r *rig) step(ctx context.Context, cx fw.Context, s *longrun.Step[ExportParams, ExportCheckpoint, ExportResult]) (longrun.Outcome[ExportCheckpoint, ExportResult], error) {
	r.mu.Lock()
	before, takes := r.before, r.stepTakes
	r.mu.Unlock()
	if before != nil {
		if err := before(ctx, s); err != nil {
			return longrun.Outcome[ExportCheckpoint, ExportResult]{}, err
		}
	}
	out, err := exportPage(ctx, cx, s)
	r.clock.Advance(takes)
	return out, err
}

// headerResolver resolves a request's Context from the tests' headers.
type headerResolver struct{}

func (headerResolver) Resolve(req *http.Request) (fw.Context, error) {
	client := req.Header.Get("X-Client")
	if client == "" {
		return fw.Context{}, httpfw.Unauthenticated("sign in")
	}
	return cxOf(client, req.Header.Get("X-Principal"), strings.Fields(req.Header.Get("X-Permissions"))...), nil
}

func cxOf(client, principal string, permissions ...string) fw.Context {
	cx := fw.ContextFor(fw.MustClientID(client))
	if principal != "" {
		cx = cx.WithPrincipal(fw.MustPrincipalID(principal))
	}
	var ps []fw.Permission
	for _, p := range permissions {
		ps = append(ps, fw.MustPermission(p))
	}
	return cx.WithPermissions(ps...)
}

func tryRig(t *testing.T, o rigOptions) (*rig, error) {
	t.Helper()
	d := fwtest.NewDatabase(t)
	r := &rig{t: t, clock: fwtest.NewClock(t0), logs: &logBuf{}, stepTakes: o.stepTakes}
	// a key for push tickets made for this test: never a literal in the repository
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"APP_ENV": "test", "DATABASE_INSTANCES_MAIN_URL": d.URL, "PUSH_DRIVER": "platform",
		"PUSH_TICKET_KEY": "test:" + base64.RawURLEncoding.EncodeToString(seed),
	}
	maps.Copy(env, o.env)
	dir := t.TempDir()
	yaml := "database:\n  instances:\n    main:\n      url: set-by-the-test\n"
	if err := os.WriteFile(filepath.Join(dir, "application.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	app := fw.New("orders", fw.WithEnvironment(env), fw.WithConfigDir(dir), fw.WithClock(r.clock),
		fw.WithLogger(slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))),
		fw.WithOutput(io.Discard, io.Discard))
	dbDecl := database.Declare(app)
	web := httpfw.Declare(app)
	outbox := usecase.Declare(app)
	pd := partitions.Declare(app)
	od := objectstore.Declare(app)
	pushDecl := push.DeclareWith(app)
	pushDecl.Topic(longrun.OwnTopicPattern("orders"))
	pushDecl.Topic(longrun.AnyTopicPattern("orders"), push.Requires(readAll.String()))
	declareOpts := o.declare
	if declareOpts == nil {
		declareOpts = []longrun.DeclareOption{longrun.ReadAll(readAll), longrun.CancelAll(cancelAll)}
	}
	runsDecl := longrun.Declare(app, web, declareOpts...)
	web.Info("orders", "1")
	web.Security("orders", "bearer", openapi.Bearer("JWT"))
	web.Operations(StartExportOp)
	r.web = web
	run, err := app.Start(t.Context(), func(ctx context.Context, b *fw.Boot) (fw.Serve, error) {
		r.boot = b
		dbs, err := database.Connect(ctx, b, dbDecl)
		if err != nil {
			return nil, err
		}
		db, _ := dbs.Default()
		r.db = db
		var tables []partitions.Option
		if !o.noTable {
			tables = append(tables, partitions.WithTable(longrun.Table(partitions.DropAfter(90*24*time.Hour))))
		}
		parts, err := partitions.Build(ctx, b, pd, dbs, tables...)
		if err != nil {
			return nil, err
		}
		if r.stores, err = objectstore.Build(ctx, b, od, objectstore.WithStore("reports", objectstore.Memory())); err != nil {
			return nil, err
		}
		opts := []longrun.Option{longrun.WithObjectStores(r.stores)}
		if o.signedResults {
			opts = append(opts, longrun.WithSignedResults())
		}
		if o.pushes {
			pushes, err := pushDecl.Build(ctx, b, db, nil)
			if err != nil {
				return nil, err
			}
			opts = append(opts, longrun.WithPushes(pushes))
		}
		runs, err := runsDecl.Build(ctx, b, db, parts, opts...)
		if err != nil {
			return nil, err
		}
		r.runs = runs
		if o.kinds != nil {
			if err := o.kinds(runs, r.stores); err != nil {
				return nil, err
			}
		} else {
			if err := longrun.Handle(runs, OrdersExport, r.step); err != nil {
				return nil, err
			}
			if err := longrun.Handle(runs, OrdersReport, reportWork{stores: r.stores}.step); err != nil {
				return nil, err
			}
		}
		if !o.noEndpoint {
			if err := runs.DeliverTo("orders", "https://orders.example.com/fc/dispatch/long-runs"); err != nil {
				return nil, err
			}
		}
		runner, err := usecase.NewRunner(b, outbox, db)
		if err != nil {
			return nil, err
		}
		events := event.NewFactory(b.Clock(), b.Ids())
		if r.export, err = usecase.Define(runner, requestExport{runs: runs, events: events}); err != nil {
			return nil, err
		}
		if r.report, err = usecase.Define(runner, requestReport{runs: runs, events: events}); err != nil {
			return nil, err
		}
		own := httpfw.NewRoutes("orders")
		own.Bind(httpfw.Handle(StartExportOp, func(ctx context.Context, cx fw.Context, in httpfw.In[httpfw.NoBody]) (longrun.RunView, error) {
			committed, err := r.export.Run(ctx, cx, RequestExport{Pages: int(exportPages.Value(in.Params))})
			if err != nil {
				return longrun.RunView{}, err
			}
			return runs.Accepted(ctx, cx, in.Header, committed.Event().Run)
		}))
		disp, err := httpfw.Compile([]*httpfw.Routes{runs.Routes(), own},
			httpfw.WithResolver(headerResolver{}), httpfw.WithClock(r.clock))
		if err != nil {
			return nil, err
		}
		r.handler = disp
		r.platform = longruntest.New(runs, db, r.clock)
		return nil, nil
	})
	if err != nil {
		return r, err
	}
	t.Cleanup(func() { _ = run.Shutdown() })
	return r, nil
}

func newRig(t *testing.T, o rigOptions) *rig {
	t.Helper()
	r, err := tryRig(t, o)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return r
}

func problemsOf(err error) string {
	var se *fw.StartupError
	if !errors.As(err, &se) {
		return fmt.Sprint(err)
	}
	var out []string
	for _, p := range se.Problems {
		out = append(out, p.String())
	}
	return strings.Join(out, "\n")
}

var (
	acmeAnn  = cxOf("acme", "usr_ann")
	acmeBob  = cxOf("acme", "usr_bob")
	globexAl = cxOf("globex", "usr_al")
)

// startExport runs the use case and returns the run's id.
func (r *rig) startExport(cx fw.Context, pages int) string {
	r.t.Helper()
	committed, err := r.export.Run(r.t.Context(), cx, RequestExport{Pages: pages})
	if err != nil {
		r.t.Fatalf("start: %v", err)
	}
	return committed.Event().Run
}

// deliverAll delivers every due job until none is left and returns how many deliveries it took.
func (r *rig) deliverAll() int {
	r.t.Helper()
	n, err := r.platform.Run(r.t.Context())
	if err != nil {
		r.t.Fatalf("deliver: %v", err)
	}
	return n
}

func (r *rig) jobs() []longruntest.Job {
	r.t.Helper()
	jobs, err := r.platform.Jobs(r.t.Context())
	if err != nil {
		r.t.Fatal(err)
	}
	return jobs
}

func (r *rig) read(cx fw.Context, id string) longrun.Run {
	r.t.Helper()
	run, ok, err := r.runs.Read(r.t.Context(), cx, id)
	if err != nil || !ok {
		r.t.Fatalf("read %s: found=%v err=%v", id, ok, err)
	}
	return run
}

func (r *rig) count(sql string, args ...any) int {
	r.t.Helper()
	var n int
	if err := r.db.Pool().QueryRow(r.t.Context(), sql, args...).Scan(&n); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (r *rig) pages(run string) int {
	r.t.Helper()
	return r.count("SELECT count(*) FROM exported_pages WHERE run = $1", run)
}

type reply struct {
	status int
	header http.Header
	body   string
}

func (a reply) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(a.body), &m); err != nil {
		t.Fatalf("not JSON: %d %q", a.status, a.body)
	}
	return m
}

func (a reply) code(t *testing.T) string {
	t.Helper()
	code, _ := a.json(t)["error"].(string)
	return code
}

// call sends a request through the dispatcher as a caller: "client principal [permissions...]".
func (r *rig) call(method, path, caller string) reply {
	r.t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = "192.0.2.1:1234"
	if parts := strings.Fields(caller); len(parts) >= 2 {
		req.Header.Set("X-Client", parts[0])
		req.Header.Set("X-Principal", parts[1])
		req.Header.Set("X-Permissions", strings.Join(parts[2:], " "))
	}
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, req)
	b, _ := io.ReadAll(rec.Result().Body)
	return reply{rec.Code, rec.Result().Header, string(b)}
}

func usecaseError(t *testing.T, err error) *usecase.Error {
	t.Helper()
	ue, ok := usecase.AsError(err)
	if !ok {
		t.Fatalf("not a use-case error: %v", err)
	}
	return ue
}
