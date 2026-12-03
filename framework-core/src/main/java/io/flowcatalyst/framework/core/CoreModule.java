package io.flowcatalyst.framework.core;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.config.Setting;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.trace.Exporter;
import io.flowcatalyst.framework.trace.Tracer;
import java.time.Duration;
import java.util.List;
import org.jspecify.annotations.Nullable;

/**
 * The built-in module: declares the settings of the lifecycle itself ({@code app.*}, service
 * settings: config-and-code contract, section 3.1), claims the {@code app} configuration
 * component, so a misspelt key under it fails start-up, and provides {@link Metrics} and {@link
 * Background}. It also declares the {@code tracing.*} settings, claims that component and provides
 * the application's {@link Tracer} (tracing contract, sections 7 and 8). Always first, so its
 * services are closed last.
 */
final class CoreModule implements Module {

  static final String ID = "core";

  static final Setting<Duration> SHUTDOWN_DRAIN =
      Setting.duration("app.shutdown.drain")
          .withDefault(Duration.ofSeconds(10))
          .describedAs("Time each shutdown step may take before it is logged as overrun.");

  static final Setting<Duration> HEALTH_TIMEOUT =
      Setting.duration("app.health.timeout")
          .withDefault(Duration.ofSeconds(2))
          .describedAs("Time each health check may take before it reports TimedOut.");

  static final Setting<List<String>> HEALTH_CRITICAL =
      Setting.stringList("app.health.critical")
          .withDefault(List.of())
          .describedAs(
              "Names of health checks that decide readiness, whatever their module asked for.");

  static final Setting<List<String>> HEALTH_INFORMATIONAL =
      Setting.stringList("app.health.informational")
          .withDefault(List.of())
          .describedAs(
              "Names of health checks that are reported but never make the application not ready.");

  static final Setting<Metrics.Driver> METRICS_DRIVER =
      Setting.enumOf("app.metrics.driver", List.of(Metrics.Driver.values()))
          .withDefault(Metrics.Driver.MEMORY)
          .describedAs("Metrics driver: memory (readable, Prometheus endpoint) or noop.");

  static final Setting<Integer> METRICS_MAX_SERIES =
      Setting.integer("app.metrics.max-series")
          .withDefault(1000)
          .describedAs(
              "Most series one metric may hold (1 to 100000); further label combinations are dropped.");

  private final @Nullable String name;
  private final @Nullable String version;
  private final @Nullable Exporter traceExporter;

  CoreModule() {
    this(null, null, null);
  }

  /**
   * @param name the application's name, or null
   * @param version the application's version, or null
   * @param traceExporter an exporter given in code, which replaces {@code tracing.exporter}; or null
   */
  CoreModule(@Nullable String name, @Nullable String version, @Nullable Exporter traceExporter) {
    this.name = name;
    this.version = version;
    this.traceExporter = traceExporter;
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    app.claimComponent("app");
    app.declare(SHUTDOWN_DRAIN);
    app.declare(HEALTH_TIMEOUT);
    app.declare(HEALTH_CRITICAL);
    app.declare(HEALTH_INFORMATIONAL);
    app.declare(METRICS_DRIVER);
    app.declare(METRICS_MAX_SERIES);
    app.provide(
        Metrics.class,
        lookup -> {
          Config config = lookup.get(Config.class);
          int maxSeries = config.get(METRICS_MAX_SERIES);
          if (maxSeries < 1 || maxSeries > 100_000) {
            throw new StartupException(
                List.of(Problem.of(ID, METRICS_MAX_SERIES.key(), "must be 1 to 100000")));
          }
          return switch (config.get(METRICS_DRIVER)) {
            case MEMORY -> Metrics.memory(maxSeries, lookup.get(MonotonicClock.class));
            case NOOP -> Metrics.noop();
          };
        });
    TracingSettings.declare(app);
    app.provide(
        TraceExport.class, lookup -> TraceExport.build(lookup, name, version, traceExporter));
    app.provide(Tracer.class, lookup -> lookup.get(TraceExport.class).tracer());
    app.provide(
        Background.class,
        lookup ->
            new Background(
                lookup.get(Health.class),
                lookup.get(Metrics.class),
                lookup.get(MonotonicClock.class),
                lookup.get(Tracer.class)));
  }

  /** Kept spans are sent from now on; what waits at shutdown is sent when the services close. */
  @Override
  public void started(App app) {
    app.get(TraceExport.class).start();
  }
}
