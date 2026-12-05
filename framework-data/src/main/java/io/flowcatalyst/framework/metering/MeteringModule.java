package io.flowcatalyst.framework.metering;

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
import io.flowcatalyst.framework.core.Unavailability;
import io.flowcatalyst.framework.database.Databases;
import io.flowcatalyst.framework.locks.LockGate;
import io.flowcatalyst.framework.locks.Locks;
import io.flowcatalyst.framework.metrics.Counter;
import io.flowcatalyst.framework.metrics.Metrics;
import java.time.Duration;
import java.time.InstantSource;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import javax.sql.DataSource;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The metering module (metering contract): the {@code metering.*} settings, the application's
 * meters, and {@link Meters}.
 *
 * <pre>{@code
 * App.builder()
 *     .module(new DatabaseModule())
 *     .module(new OutboxModule())
 *     .module(new UseCaseModule())
 *     .module(new FlowCatalystModule())
 *     .module(MeteringModule.builder()
 *         .meter(SHIPMENTS_DISPATCHED)
 *         .meter(PAGES_RENDERED)
 *         .platform(PlatformMetering.platform()) // framework-flowcatalyst: the check and the sync
 *         .locks()
 *         .build())
 * }</pre>
 *
 * <p>Start-up problems, reported together: a malformed meter, a meter code of another application,
 * two meters with one code, the {@code log} driver outside {@code local} and {@code test}, the {@code
 * platform} driver without the platform ({@link Builder#platform}) or with it disabled. Both drivers
 * read the outbox of the default database ({@code DatabaseModule}): the {@code log} driver the rows it
 * logs, the {@code platform} driver the rows the platform refused (unless {@code
 * metering.refusals.interval} is {@code 0s}).
 */
public final class MeteringModule implements Module {

  /** The module's id; it claims the configuration component {@code metering}. */
  public static final String ID = "metering";

  /** The values of {@code metering.driver}. */
  public enum Driver {
    /**
     * The default: {@code USAGE} rows are delivered by the platform's outbox processor and a check
     * asks the platform. It needs the platform ({@link Builder#platform}), enabled.
     */
    PLATFORM,
    /**
     * For local development and tests only ({@code APP_ENV} local or test): a {@code USAGE} row is
     * written as usual and, in place of delivery, the module logs one INFO line for it and marks it
     * handled; every check is allowed.
     */
    LOG
  }

  /** {@code metering.driver}. */
  public static final Setting<Driver> DRIVER =
      Setting.enumOf("metering.driver", List.of(Driver.values()))
          .withDefault(Driver.PLATFORM)
          .describedAs(
              "Where usage goes: platform (the platform's outbox processor delivers USAGE rows and a quota check asks the platform) or log (local and test only: each row is logged in place of delivery and every check is allowed).");

  /** {@code metering.check.cache-ttl}. */
  public static final Setting<Duration> CHECK_CACHE_TTL =
      Setting.duration("metering.check.cache-ttl")
          .withDefault(Duration.ofSeconds(10))
          .describedAs(
              "How long a quota check's answer is kept in the process per client and meter (0 to 5m; 0 keeps none). An exceeded answer is kept at most until its window ends.");

  /** {@code metering.check.timeout}. */
  public static final Setting<Duration> CHECK_TIMEOUT =
      Setting.duration("metering.check.timeout")
          .withDefault(Duration.ofMillis(500))
          .describedAs(
              "Longest wait for the platform's answer to a quota check (50ms to 5s); a check that takes longer is unavailable.");

  /** {@code metering.refusals.interval}. */
  public static final Setting<Duration> REFUSALS_INTERVAL =
      Setting.duration("metering.refusals.interval")
          .withDefault(Duration.ofMinutes(1))
          .describedAs(
              "How often the platform driver looks in the outbox for USAGE rows the platform refused, to count and log each once (10s to 1h); 0s turns the loop off.");

  /** Makes the platform from what the application provides ({@code PlatformMetering.platform()}). */
  @FunctionalInterface
  public interface PlatformFactory {

    /**
     * Makes the platform.
     *
     * @param lookup the application's services
     * @return the platform
     */
    MeteringPlatform create(Lookup lookup);

    /**
     * Called once while the module registers, with the declared meters, so that the platform can add
     * them to what it sends at the sync ({@code PlatformMetering} contributes them as the category
     * {@code METERS}). The default does nothing.
     *
     * @param app the application being built
     * @param meters the declared meters, in order
     */
    default void register(AppBuilder app, List<Meter> meters) {}
  }

  private static final Logger LOG = LoggerFactory.getLogger(MeteringModule.class);

  private final List<Meter> meters;
  private final @Nullable PlatformFactory platform;
  private final boolean locks;

  private MeteringModule(Builder builder) {
    this.meters = List.copyOf(builder.meters);
    this.platform = builder.platform;
    this.locks = builder.locks;
  }

  /**
   * A builder.
   *
   * @return the builder
   */
  public static Builder builder() {
    return new Builder();
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    app.claimComponent("metering");
    app.declare(DRIVER);
    app.declare(CHECK_CACHE_TTL);
    app.declare(CHECK_TIMEOUT);
    app.declare(REFUSALS_INTERVAL);
    if (platform != null) {
      // PlatformMetering's sync sends them as the category METERS (framework-flowcatalyst)
      platform.register(app, meters);
    }
    app.provide(Meters.class, this::build);
  }

  private Meters build(Lookup lookup) {
    Config config = lookup.get(Config.class);
    List<Problem> problems = new ArrayList<>();
    Driver driver = config.get(DRIVER);
    Duration ttl = config.get(CHECK_CACHE_TTL);
    if (ttl.isNegative() || ttl.compareTo(Duration.ofMinutes(5)) > 0) {
      problems.add(Problem.of(ID, CHECK_CACHE_TTL.key(), "must be 0s to 5m, was " + ttl));
    }
    Duration timeout = config.get(CHECK_TIMEOUT);
    if (timeout.compareTo(Duration.ofMillis(50)) < 0 || timeout.compareTo(Duration.ofSeconds(5)) > 0) {
      problems.add(Problem.of(ID, CHECK_TIMEOUT.key(), "must be 50ms to 5s, was " + timeout));
    }
    Duration refusalsEvery = config.get(REFUSALS_INTERVAL);
    if (!refusalsEvery.isZero()
        && (refusalsEvery.compareTo(Duration.ofSeconds(10)) < 0 || refusalsEvery.compareTo(Duration.ofHours(1)) > 0)) {
      problems.add(Problem.of(ID, REFUSALS_INTERVAL.key(), "must be 0s (off) or from 10s to 1h, was " + refusalsEvery));
    }
    String env = config.environment();
    MeteringPlatform made = null;
    String application = null;
    switch (driver) {
      case LOG -> {
        if (!env.equals("local") && !env.equals("test")) {
          problems.add(
              Problem.of(
                  ID,
                  DRIVER.key(),
                  "the log driver is allowed only when APP_ENV is local or test (it is '"
                      + env
                      + "'); elsewhere usage goes to the platform"));
        }
      }
      case PLATFORM -> {
        if (platform != null) {
          made = platform.create(lookup);
        }
        if (made == null || !made.enabled()) {
          problems.add(
              Problem.of(
                  ID,
                  DRIVER.key(),
                  "the platform driver needs the FlowCatalyst module, enabled: build with"
                      + " MeteringModule.builder().platform(PlatformMetering.platform()), or set metering.driver to log"
                      + " (APP_ENV local or test only)"));
        } else {
          application = made.application();
        }
      }
    }
    Map<String, Meter> declared = new LinkedHashMap<>();
    for (Meter meter : meters) {
      for (String problem : meter.problems(application)) {
        problems.add(Problem.of(ID, "meter " + meter.code(), problem));
      }
      if (declared.containsKey(meter.code())) {
        problems.add(Problem.of(ID, "meter " + meter.code(), "two meters have the code '" + meter.code() + "'"));
        continue;
      }
      declared.put(meter.code(), meter);
    }
    if (!problems.isEmpty()) {
      throw new StartupException(problems);
    }
    Metrics metrics = lookup.get(Metrics.class);
    Counter recorded =
        metrics.counter(
            "fw_usage_recorded_total", "USAGE rows written to the outbox, by meter, counted once the use case has committed.", "meter");
    Counter checks =
        metrics.counter(
            "fw_usage_checks_total",
            "Quota checks by meter and outcome: allowed, exceeded, unavailable, allowed_cached, exceeded_cached.",
            "meter",
            "outcome");
    Counter refused =
        metrics.counter(
            "fw_usage_refused_total",
            "USAGE rows the platform refused (a bug in the application: the row is kept and not retried), by meter and the platform's code; each row once.",
            "meter",
            "code");
    return new Meters(
        driver,
        declared,
        driver == Driver.PLATFORM ? made : null,
        lookup.get(Ids.class),
        lookup.get(InstantSource.class),
        ttl,
        timeout,
        recorded,
        checks,
        refused);
  }

  @Override
  public void boot(App app) {
    Meters meters = app.get(Meters.class);
    Config config = app.config();
    // a check that could not be asked and refuses is a 503 with Retry-After, logged at WARN
    app.get(Unavailability.class)
        .add(failure -> failure instanceof QuotaUnavailableException ? new Unavailability.Result(null) : null);
    Background background = app.get(Background.class);
    if (meters.driver() == Driver.LOG) {
      // without the platform the application's name is the first segment of every meter
      String name = app.name().orElse(null);
      List<Problem> problems = new ArrayList<>();
      for (Meter meter : this.meters) {
        if (name != null) {
          for (String problem : meter.problems(name)) {
            problems.add(Problem.of(ID, "meter " + meter.code(), problem));
          }
        }
      }
      if (!problems.isEmpty()) {
        throw new StartupException(problems);
      }
      DataSource dataSource = app.get(Databases.class).defaultInstance().dataSource();
      LOG.atInfo()
          .addKeyValue("environment", config.environment())
          .log(
              "metering: the log driver logs each USAGE row in place of delivery and allows every check; in production usage goes to the platform");
      background.loop(Meters.LOG_LOOP_NAME, LoopOptions.every(Meters.LOG_POLL_INTERVAL), tick -> meters.logPass(dataSource));
      return;
    }
    Duration every = config.get(REFUSALS_INTERVAL);
    if (every.isPositive()) {
      DataSource dataSource = app.get(Databases.class).defaultInstance().dataSource();
      LoopOptions options = LoopOptions.every(every).initialDelay(every).jitter(every.dividedBy(10));
      if (locks) {
        options = options.gatedBy(LockGate.service(app.get(Locks.class), Meters.REFUSALS_LOCK_NAME, Meters.REFUSALS_LEASE));
      }
      background.loop(Meters.REFUSALS_LOOP_NAME, options, tick -> meters.refusalsPass(dataSource));
    }
  }

  /** What the module works with; facts of code, not settings. */
  public static final class Builder {

    private final List<Meter> meters = new ArrayList<>();
    private @Nullable PlatformFactory platform;
    private boolean locks;

    private Builder() {}

    /**
     * Declares a meter. A meter that is not given here cannot be recorded on or checked.
     *
     * @param meter the meter
     * @return this
     */
    public Builder meter(Meter meter) {
      meters.add(meter);
      return this;
    }

    /**
     * Gives the module the platform ({@code PlatformMetering.platform()} in {@code
     * framework-flowcatalyst}, or a {@link MeteringTestPlatform}): the platform driver needs it,
     * enabled. {@code PlatformMetering.platform()} also adds the meters to what the platform's sync
     * sends.
     *
     * @param factory makes the platform
     * @return this
     */
    public Builder platform(PlatformFactory factory) {
      this.platform = factory;
      return this;
    }

    /**
     * Puts the refusals loop behind the service lock {@link Meters#REFUSALS_LOCK_NAME} on the default
     * lock instance, so that one replica runs each pass. Without it every replica looks; that is
     * safe (a row is marked and returned by one statement, so it is counted by one pass) and only
     * repeats a cheap look.
     *
     * @return this
     */
    public Builder locks() {
      this.locks = true;
      return this;
    }

    /**
     * Builds the module.
     *
     * @return the module
     */
    public MeteringModule build() {
      return new MeteringModule(this);
    }
  }
}
