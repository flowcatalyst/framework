package io.flowcatalyst.framework.longrun;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.config.Setting;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Background;
import io.flowcatalyst.framework.core.Ids;
import io.flowcatalyst.framework.core.LoopOptions;
import io.flowcatalyst.framework.core.Lookup;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.database.Databases;
import io.flowcatalyst.framework.database.MigrationSet;
import io.flowcatalyst.framework.http.Operation;
import io.flowcatalyst.framework.http.Outcome;
import io.flowcatalyst.framework.http.PathParam;
import io.flowcatalyst.framework.http.QueryParam;
import io.flowcatalyst.framework.http.RouteOptions;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.http.openapi.OpenApi;
import io.flowcatalyst.framework.locks.LockGate;
import io.flowcatalyst.framework.locks.Locks;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.objectstore.ObjectStores;
import io.flowcatalyst.framework.partitions.Interval;
import io.flowcatalyst.framework.partitions.Key;
import io.flowcatalyst.framework.partitions.Partitions;
import io.flowcatalyst.framework.partitions.Retention;
import io.flowcatalyst.framework.partitions.Table;
import io.flowcatalyst.framework.push.Pushes;
import java.time.Duration;
import java.time.InstantSource;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;
import java.util.regex.Pattern;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The long-running operations module (long-running operations contract): the {@code longrun.*}
 * settings, the migration set that creates {@code fw_long_runs}, the read, list and cancel
 * operations (in the OpenAPI document), the result route, the repair loop and, in {@code local} and
 * {@code test} only, the local driver. It provides {@link LongRuns}.
 *
 * <pre>{@code
 * App.builder()
 *     .module(new DatabaseModule())
 *     .module(PartitionsModule.builder().table(LongRunModule.table(Retention.dropAfter(Duration.ofDays(90)))).build())
 *     .module(LongRunModule.builder()
 *         .readAll("orders:admin:long-runs:read")
 *         .cancelAll("orders:admin:long-runs:cancel")
 *         .pushes()
 *         .objectStores()
 *         .build())
 *     .module(new LongRunReceiverModule()) // framework-flowcatalyst: the platform delivers the jobs
 *     ...
 * }</pre>
 *
 * <p>The table must be registered with the partition manager ({@link #table}): start-up is refused
 * otherwise.
 */
public final class LongRunModule implements Module {

  /** The module's id; it claims the configuration component {@code longrun}. */
  public static final String ID = "longrun";

  /** How long a delivery goes on taking steps of a run before it hands over to a follow-up job. */
  public static final Setting<Duration> DELIVERY_BUDGET =
      Setting.duration("longrun.delivery-budget")
          .withDefault(Duration.ofSeconds(10))
          .describedAs("How long a delivery goes on taking steps of a run before it hands over to a follow-up dispatch job (0s to 10m).");

  /** The wait before a failed step is tried again; doubled for each failure in a row. */
  public static final Setting<Duration> RETRY_BACKOFF =
      Setting.duration("longrun.retry-backoff")
          .withDefault(Duration.ofSeconds(5))
          .describedAs("The wait before a failed step is tried again; doubled for each failure in a row, at most 5 minutes (0s to 5m).");

  /** The shortest time between two progress pushes of one run. */
  public static final Setting<Duration> PROGRESS_INTERVAL =
      Setting.duration("longrun.progress-interval")
          .withDefault(Duration.ofSeconds(1))
          .describedAs("The shortest time between two progress pushes of one run (0s to 1m).");

  /** The largest checkpoint, and the largest parameters, of a run, in bytes of JSON. */
  public static final Setting<Integer> MAX_CHECKPOINT_BYTES =
      Setting.integer("longrun.max-checkpoint-bytes")
          .withDefault(64 * 1024)
          .describedAs("The largest checkpoint, and the largest parameters, of a run, in bytes of JSON (1024 to 1048576).");

  /** The largest result stored on a run's record, in bytes of JSON. */
  public static final Setting<Integer> MAX_RESULT_BYTES =
      Setting.integer("longrun.max-result-bytes")
          .withDefault(64 * 1024)
          .describedAs("The largest result stored on a run's record, in bytes of JSON (1024 to 1048576).");

  /** The platform's id of the dispatch pool the runs' jobs use. */
  public static final Setting<String> DISPATCH_POOL_ID =
      Setting.string("longrun.dispatch-pool-id").describedAs("The platform's id of the dispatch pool the runs' jobs use.");

  /** How often the repair loop looks for runs that nothing ended at their deadline; 0s is off. */
  public static final Setting<Duration> REPAIR_INTERVAL =
      Setting.duration("longrun.repair-interval")
          .withDefault(Duration.ofHours(1))
          .describedAs("How often the repair loop looks for runs that nothing ended at their deadline (1m to 24h); 0s turns the loop off.");

  /** How long past its deadline a run must be before the repair loop ends it. */
  public static final Setting<Duration> REPAIR_GRACE =
      Setting.duration("longrun.repair-grace")
          .withDefault(Duration.ofMinutes(10))
          .describedAs(
              "How long past its deadline a run must be before the repair loop ends it, so that a deadline timer that is only late is not taken for a lost one (1m to 24h).");

  private static final Logger LOG = LoggerFactory.getLogger(LongRunModule.class);
  private static final Pattern LITERAL_PATH = Pattern.compile("(/[A-Za-z0-9._~-]+)+");
  private static final Pattern POOL_ID = Pattern.compile("[0-9A-Za-z_-]{1,17}");

  /** The longest wait before the first pass of the repair loop after start-up. */
  static volatile Duration repairFirstDelay = Duration.ofMinutes(1);

  static final PathParam<String> RUN_ID = PathParam.string("id");
  static final QueryParam<@Nullable String> KIND_QUERY = QueryParam.string("kind").optional();
  static final QueryParam<@Nullable State> STATE_QUERY = QueryParam.enumOf("state", State.class).optional();
  static final QueryParam<Boolean> ALL_QUERY = QueryParam.bool("all").defaultValue(false);
  static final QueryParam<Integer> LIMIT_QUERY = QueryParam.integer("limit").defaultValue(20);
  static final QueryParam<@Nullable String> AFTER_QUERY = QueryParam.string("after").optional();

  private final Builder b;
  private final String base;
  private final Operation<io.flowcatalyst.framework.http.NoBody, RunView> getOp;
  private final Operation<io.flowcatalyst.framework.http.NoBody, RunPage> listOp;
  private final Operation<io.flowcatalyst.framework.http.NoBody, RunView> cancelOp;

  private LongRunModule(Builder builder) {
    this.b = builder;
    this.base = LITERAL_PATH.matcher(builder.basePath).matches() ? builder.basePath : LongRuns.DEFAULT_BASE_PATH;
    this.getOp =
        Operation.get(base + "/long-runs/{id}", RunView.class)
            .id("getLongRun")
            .summary("Read a long-running operation")
            .tag("long-runs")
            .path(RUN_ID)
            .requiresContext()
            .error(404, "NOT_FOUND", "there is no such run, or it is not the caller's to read")
            .build();
    this.listOp =
        Operation.get(base + "/long-runs", RunPage.class)
            .id("listLongRuns")
            .summary("List long-running operations, newest first")
            .tag("long-runs")
            .query(KIND_QUERY, STATE_QUERY, ALL_QUERY, LIMIT_QUERY, AFTER_QUERY)
            .requiresContext()
            .error(403, "FORBIDDEN", "all=true needs the permission to read the runs of others")
            .build();
    this.cancelOp =
        Operation.post(base + "/long-runs/{id}/cancel", RunView.class)
            .id("cancelLongRun")
            .summary("Ask for a long-running operation to be stopped")
            .tag("long-runs")
            .path(RUN_ID)
            .requiresContext()
            .error(403, "FORBIDDEN", "the caller may read the run but not cancel it")
            .error(404, "NOT_FOUND", "there is no such run, or it is not the caller's to read")
            .build();
  }

  /**
   * A builder.
   *
   * @return the builder
   */
  public static Builder builder() {
    return new Builder();
  }

  /**
   * The declaration of {@code fw_long_runs} for the partition manager: partitioned on the id, by
   * week, four weeks created ahead. The retention is the application's choice (how long a finished
   * run stays readable) and has no default. Give it to {@code PartitionsModule.builder().table(...)};
   * start-up is refused without it.
   *
   * @param retention how long a finished run stays readable, for example {@code
   *     Retention.dropAfter(Duration.ofDays(90))}
   * @return the table
   */
  public static Table table(Retention retention) {
    return Table.named(LongRuns.TABLE_NAME)
        .by(Key.byId(LongRuns.ID_PREFIX))
        .interval(Interval.WEEK)
        .ahead(4)
        .retention(retention);
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    app.claimComponent("longrun");
    app.declare(DELIVERY_BUDGET);
    app.declare(RETRY_BACKOFF);
    app.declare(PROGRESS_INTERVAL);
    app.declare(MAX_CHECKPOINT_BYTES);
    app.declare(MAX_RESULT_BYTES);
    app.declare(DISPATCH_POOL_ID);
    app.declare(REPAIR_INTERVAL);
    app.declare(REPAIR_GRACE);
    MigrationSet.contribute(app, LongRunModule.class, "db/migration/longrun");
    OpenApi.declare(app, getOp, listOp, cancelOp);
    app.provide(LongRuns.class, this::build);
  }

  private static void range(List<Problem> problems, Setting<Duration> setting, Duration value, Duration min, Duration max) {
    if (value.compareTo(min) < 0 || value.compareTo(max) > 0) {
      problems.add(Problem.of(ID, setting.key(), "must be " + min + " to " + max + ", was " + value));
    }
  }

  private LongRuns build(Lookup lookup) {
    Config config = lookup.get(Config.class);
    List<Problem> problems = new ArrayList<>();
    if (!LITERAL_PATH.matcher(b.basePath).matches()) {
      problems.add(Problem.of(ID, null, "the base path \"" + b.basePath + "\" must be literal segments such as /api"));
    }
    Duration budget = config.get(DELIVERY_BUDGET);
    range(problems, DELIVERY_BUDGET, budget, Duration.ZERO, Duration.ofMinutes(10));
    Duration backoff = config.get(RETRY_BACKOFF);
    range(problems, RETRY_BACKOFF, backoff, Duration.ZERO, Duration.ofMinutes(5));
    Duration pushEvery = config.get(PROGRESS_INTERVAL);
    range(problems, PROGRESS_INTERVAL, pushEvery, Duration.ZERO, Duration.ofMinutes(1));
    int maxCheckpoint = config.get(MAX_CHECKPOINT_BYTES);
    if (maxCheckpoint < 1024 || maxCheckpoint > 1 << 20) {
      problems.add(Problem.of(ID, MAX_CHECKPOINT_BYTES.key(), "must be 1024 to 1048576, was " + maxCheckpoint));
    }
    int maxResult = config.get(MAX_RESULT_BYTES);
    if (maxResult < 1024 || maxResult > 1 << 20) {
      problems.add(Problem.of(ID, MAX_RESULT_BYTES.key(), "must be 1024 to 1048576, was " + maxResult));
    }
    String pool = config.find(DISPATCH_POOL_ID).orElse(null);
    if (pool != null && !POOL_ID.matcher(pool).matches()) {
      problems.add(Problem.of(ID, DISPATCH_POOL_ID.key(), "must match [0-9A-Za-z_-]{1,17}"));
    }
    Duration repairEvery = config.get(REPAIR_INTERVAL);
    if (!repairEvery.isZero() && (repairEvery.compareTo(Duration.ofMinutes(1)) < 0 || repairEvery.compareTo(Duration.ofHours(24)) > 0)) {
      problems.add(Problem.of(ID, REPAIR_INTERVAL.key(), "must be 0s (off) or from 1m to 24h, was " + repairEvery));
    }
    Duration repairGrace = config.get(REPAIR_GRACE);
    range(problems, REPAIR_GRACE, repairGrace, Duration.ofMinutes(1), Duration.ofHours(24));
    String env = config.environment();
    if (b.signResults && !b.objectStores) {
      problems.add(Problem.of(ID, null, "signedResults() needs objectStores(): the result route reads the object from the stores"));
    }
    if (b.local && !env.equals("local") && !env.equals("test")) {
      problems.add(
          Problem.of(
              ID,
              null,
              "LongRunModule.builder().localDelivery() delivers the runs' dispatch jobs in this process and is allowed only when APP_ENV"
                  + " is local or test (it is '"
                  + env
                  + "'); in every other environment the platform delivers them (LongRunReceiverModule in framework-flowcatalyst)"));
    }
    if (!problems.isEmpty()) {
      throw new StartupException(problems);
    }
    return new LongRuns(
        lookup.get(Databases.class).defaultInstance().dataSource(),
        lookup.get(InstantSource.class),
        lookup.get(Ids.class),
        lookup.get(Metrics.class),
        b.pushes ? lookup.get(Pushes.class) : null,
        b.objectStores ? lookup.get(ObjectStores.class) : null,
        new LongRuns.Settings(
            budget,
            backoff,
            pushEvery,
            maxCheckpoint,
            maxResult,
            pool,
            repairGrace,
            base,
            b.readAll,
            b.cancelAll,
            b.local,
            b.signResults));
  }

  /** Refuses to start when fw_long_runs is not registered with the partition manager. */
  private static void requireRegisteredTable(App app) {
    Optional<Partitions> partitions = app.find(Partitions.class);
    if (partitions.isPresent() && partitions.get().tables().contains(LongRuns.TABLE_NAME)) {
      return;
    }
    throw new StartupException(
        List.of(
            Problem.of(
                ID,
                LongRuns.TABLE_NAME,
                "the table "
                    + LongRuns.TABLE_NAME
                    + " is not registered with the partition manager: add PartitionsModule.builder().table(LongRunModule.table(retention))"
                    + " to the application's modules (framework-partitions), or the table to the PartitionsModule the application already has")));
  }

  @Override
  public void boot(App app) {
    requireRegisteredTable(app);
    LongRuns runs = app.get(LongRuns.class);
    Background background = app.get(Background.class);
    Duration repairEvery = app.config().get(REPAIR_INTERVAL);
    if (repairEvery.compareTo(Duration.ZERO) > 0) {
      Duration first = repairEvery.compareTo(repairFirstDelay) < 0 ? repairEvery : repairFirstDelay;
      LoopOptions options = LoopOptions.every(repairEvery).initialDelay(first).jitter(repairEvery.dividedBy(10));
      if (b.locks) {
        options = options.gatedBy(LockGate.service(app.get(Locks.class), LongRuns.REPAIR_LOCK_NAME, LongRuns.REPAIR_LEASE));
      }
      background.loop(LongRuns.REPAIR_LOOP_NAME, options, tick -> runs.repair());
    }
    Routes routes = app.get(Routes.class).forModule(ID);
    routes.bind(getOp, request -> runs.view(request.context(), request.path(RUN_ID)));
    routes.bind(
        listOp,
        request -> {
          int limit = request.query(LIMIT_QUERY);
          if (limit < 1 || limit > 100) {
            return Outcome.failed(400, "VALIDATION", "limit must be 1 to 100");
          }
          return runs.list(
              request.context(),
              new ListOptions(
                  request.query(KIND_QUERY), request.query(STATE_QUERY), request.query(ALL_QUERY), limit, request.query(AFTER_QUERY)));
        });
    routes.bind(cancelOp, request -> runs.cancel(request.context(), request.path(RUN_ID)));
    if (b.objectStores) {
      routes.get(base + "/long-runs/{id}/result", new ResultRoute(runs), RouteOptions.requiresContext());
    }
    if (b.local) {
      String application = app.name().orElse(null);
      if (application == null) {
        throw new StartupException(
            List.of(
                Problem.of(
                    ID,
                    null,
                    "localDelivery() needs the application's name (App.builder().name(...)): it is the application code of the runs' jobs"
                        + " and of their end event")));
      }
      LocalDriver driver = new LocalDriver(runs, application);
      runs.deliverLocally(application);
      LOG.atInfo()
          .addKeyValue("environment", app.config().environment())
          .log(
              "long runs are delivered in this process by the local driver (localDelivery()): one job at a time, picked up at the next"
                  + " poll; in production the platform delivers them");
      background.loop(LongRuns.LOCAL_LOOP_NAME, LoopOptions.every(LongRuns.LOCAL_POLL_INTERVAL), tick -> driver.poll(tick::stopping));
    }
  }

  /** What the module works with; facts of code, not settings. */
  public static final class Builder {

    private String basePath = LongRuns.DEFAULT_BASE_PATH;
    private @Nullable String readAll;
    private @Nullable String cancelAll;
    private boolean pushes;
    private boolean objectStores;
    private boolean locks;
    private boolean local;
    private boolean signResults;

    private Builder() {}

    /**
     * The path the routes are served under (default {@code /api}): literal segments, no trailing
     * slash. The routes are {@code {base}/long-runs}, {@code {base}/long-runs/{id}}, {@code
     * {base}/long-runs/{id}/cancel} and {@code {base}/long-runs/{id}/result}.
     *
     * @param path the path
     * @return this
     */
    public Builder basePath(String path) {
      this.basePath = path;
      return this;
    }

    /**
     * The permission whose holders may read and list every run of their client. Without it only the
     * principal that started a run reads it.
     *
     * @param permission the permission, for example {@code orders:admin:long-runs:read}
     * @return this
     */
    public Builder readAll(String permission) {
      this.readAll = permission;
      return this;
    }

    /**
     * The permission whose holders may cancel every run of their client that they may read. Without
     * it only the principal that started a run cancels it.
     *
     * @param permission the permission
     * @return this
     */
    public Builder cancelAll(String permission) {
      this.cancelAll = permission;
      return this;
    }

    /**
     * Writes a push when a run changes (contract section 10), with the push module's {@code Pushes}:
     * on every change of state, and on progress at most once per {@code longrun.progress-interval}.
     * Without it the module pushes nothing and a view names no topic.
     *
     * @return this
     */
    public Builder pushes() {
      this.pushes = true;
      return this;
    }

    /**
     * Lets the result route read a run's result object from the object stores (contract section 11),
     * through this application. Without it the route does not exist and a view's result object has
     * no link. With {@link #signedResults()} the route redirects to a signed URL instead.
     *
     * @return this
     */
    public Builder objectStores() {
      this.objectStores = true;
      return this;
    }

    /**
     * Puts the repair loop behind the service lock {@link LongRuns#REPAIR_LOCK_NAME} on the default
     * lock instance, so that one replica runs each pass. Without it every replica looks; that is safe
     * (a run is ended under its own lock by a guarded update) and only repeats a cheap look.
     *
     * @return this
     */
    public Builder locks() {
      this.locks = true;
      return this;
    }

    /**
     * Makes the result route answer {@code 303} with a signed read URL of the result object (contract
     * section 11, Go's {@code longrun.WithSignedResults}), so that the bytes go from the store to the
     * caller and not through this process. It needs {@link #objectStores()}. The read rule is
     * checked first, on every request; then the key is looked up, so that a value that is gone is
     * the route's {@code 404}; then the URL is made, as a download with the run's file name, working
     * for {@link LongRuns#RESULT_LINK_EXPIRY}. A store that cannot sign or cannot list ({@code
     * ObjectStoreUnsupportedException}: a memory or folder store without {@code
     * object-stores.signed-urls.public-base-url}) keeps the answer without it: the bytes through this
     * process. A view, a push, an event and the result never carry a signed URL: the view's link
     * stays the path of the result route.
     *
     * @return this
     */
    public Builder signedResults() {
      this.signResults = true;
      return this;
    }

    /**
     * Makes the module deliver the runs' dispatch jobs itself, in this process, instead of the
     * platform (contract section 6a): a loop reads the runs' pending job rows from the outbox and
     * gives each one that is due to {@link LongRuns#deliver}. It is for a developer without the
     * platform and for tests, allowed only when {@code APP_ENV} is local or test: anywhere else
     * start-up is refused. It cannot be used together with the platform's receiver. Choose it in code
     * from the environment, never from a setting.
     *
     * <p>What differs from production: one process delivers one job at a time; a job is picked up at
     * the next poll, by the application's clock; the jobs' code and events carry the application's
     * name ({@code App.builder().name}) as the application code; only the runs' jobs are delivered,
     * so the application's other dispatch jobs and its events still wait for a platform.
     *
     * @return this
     */
    public Builder localDelivery() {
      this.local = true;
      return this;
    }

    /**
     * Builds the module.
     *
     * @return the module
     */
    public LongRunModule build() {
      return new LongRunModule(this);
    }
  }
}
