package io.flowcatalyst.framework.http.vertx;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.config.Secret;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Criticality;
import io.flowcatalyst.framework.core.HealthReport;
import io.flowcatalyst.framework.core.HealthResult;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.core.MonotonicClock;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.core.Unavailability;
import io.flowcatalyst.framework.http.ContextResolver;
import io.flowcatalyst.framework.http.CorsPolicy;
import io.flowcatalyst.framework.http.Dispatcher;
import io.flowcatalyst.framework.http.HttpServer;
import io.flowcatalyst.framework.http.HttpSettings;
import io.flowcatalyst.framework.http.MetricsEndpoint;
import io.flowcatalyst.framework.http.RequestTracing;
import io.flowcatalyst.framework.http.Response;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.http.openapi.OpenApi;
import io.flowcatalyst.framework.http.sse.EventStreams;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.trace.Tracer;
import java.time.InstantSource;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Vert.x 5 + virtual threads HTTP server module (id {@code http}): drop-in replacement for
 * {@code JettyHttpModule} providing {@link Routes}, {@link HttpServer}, {@link VertxHttpServer},
 * and {@link EventStreams}, health and metrics endpoints, {@code openapi} and {@code routes}
 * declaration-phase commands, and graceful drain.
 */
public final class VertxHttpModule implements Module {

  private static final Logger LOG = LoggerFactory.getLogger(VertxHttpModule.class);

  /** The module id. */
  public static final String ID = HttpSettings.MODULE_ID;

  private volatile List<String> documentProblems = List.of();

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    HttpSettings.declareAll(app);
    app.provide(
        Routes.class,
        lookup -> {
          Routes routes = new Routes(lookup.get(Config.class).environment());
          routes.declare(OpenApi.operations(lookup));
          documentProblems = OpenApi.check(lookup);
          return routes;
        });
    app.provide(
        EventStreams.class,
        lookup -> new EventStreams(lookup.get(Config.class).get(HttpSettings.SSE_HEARTBEAT)));
    app.command(OpenApi.command());
    app.command(OpenApi.routesCommand());
    app.provide(
        VertxHttpServer.class,
        lookup -> {
          Config config = lookup.get(Config.class);
          int port = config.get(HttpSettings.PORT);
          if (port < 0 || port > 65_535) {
            throw new IllegalArgumentException("http.port must be between 0 and 65535");
          }
          long maxBody = config.get(HttpSettings.MAX_BODY_BYTES);
          if (maxBody < 0) {
            throw new IllegalArgumentException("http.max-body-bytes must not be negative");
          }
          int maxConns = HttpSettings.validateMaxConnections(config);
          return new VertxHttpServer(
              config.get(HttpSettings.HOST),
              port,
              maxBody,
              maxConns,
              config.get(HttpSettings.REQUEST_TIMEOUT),
              config.find(HttpSettings.SHUTDOWN_GRACE).orElse(null),
              lookup.get(MonotonicClock.class));
        });
    app.provide(HttpServer.class, lookup -> lookup.get(VertxHttpServer.class));
  }

  @Override
  public void boot(App app) {
    Routes routes = app.get(Routes.class);
    VertxHttpServer server = app.get(VertxHttpServer.class);
    Routes own = routes.forServer(ID);
    routes.unavailability(app.get(Unavailability.class));
    server.beforeDrain(app.get(EventStreams.class)::closeAll);
    own.get("/health/live", r -> Response.json(200, Map.of("status", "UP")));
    own.get("/health/ready", r -> ready(app, server));
    CorsPolicy cors = HttpSettings.cors(app.config());
    if (cors != null) {
      routes.cors(cors);
    }
    if (app.config().get(HttpSettings.METRICS_ENABLED)) {
      String path = app.config().get(HttpSettings.METRICS_PATH);
      if (!HttpSettings.LITERAL_PATH.matcher(path).matches()) {
        throw new StartupException(
            List.of(
                Problem.of(
                    ID, HttpSettings.METRICS_PATH.key(), "must be literal segments such as /metrics")));
      }
      Secret token =
          app.config()
              .find(HttpSettings.METRICS_BEARER_TOKEN)
              .filter(t -> !t.reveal().isBlank())
              .orElse(null);
      if (token == null) {
        LOG.warn("http: the metrics endpoint {} is enabled without http.metrics.bearer-token", path);
      }
      Metrics metrics = app.get(Metrics.class);
      if (!metrics.readable()) {
        LOG.warn("http: the metrics endpoint is enabled but app.metrics.driver records nothing");
      }
      own.get(path, MetricsEndpoint.handler(metrics, token));
    }
  }

  @Override
  public void serve(App app) {
    Routes routes = app.get(Routes.class);
    VertxHttpServer server = app.get(VertxHttpServer.class);
    ContextResolver resolver = app.find(ContextResolver.class).orElse(null);
    RequestTracing tracing =
        RequestTracing.of(
            app.get(Tracer.class), app.get(InstantSource.class), app.name().orElse(null));
    Dispatcher dispatcher =
        routes.compile(resolver, app.get(MonotonicClock.class), app.get(Metrics.class), tracing);
    if (!documentProblems.isEmpty()) {
      throw new StartupException(
          documentProblems.stream()
              .map(p -> Problem.of(ID, "openapi", "the OpenAPI document cannot be written: " + p))
              .toList());
    }
    for (String line : dispatcher.describeRoutes()) {
      LOG.info("route {}", line);
    }
    server.beforeDrain(dispatcher.drain()::begin);
    server.start(dispatcher, app.shutdownDrain());
  }

  @Override
  public void stopServing(App app) {
    app.get(VertxHttpServer.class).stop();
  }

  private static Response ready(App app, HttpServer server) {
    if (server.isDraining()) {
      return Response.json(503, Map.of("status", "DOWN", "reason", "shutting down"));
    }
    HealthReport report = app.health().check();
    Map<String, Object> checks = new LinkedHashMap<>();
    for (Map.Entry<String, HealthResult> e : report.results().entrySet()) {
      Map<String, Object> one = new LinkedHashMap<>();
      switch (e.getValue()) {
        case HealthResult.Up up -> one.put("status", "UP");
        case HealthResult.Down down -> {
          one.put("status", "DOWN");
          one.put("reason", down.reason());
        }
        case HealthResult.TimedOut timedOut -> one.put("status", "TIMED_OUT");
      }
      if (report.criticality(e.getKey()) == Criticality.INFORMATIONAL) {
        one.put("informational", true);
      }
      checks.put(e.getKey(), one);
    }
    String status = report.isUp() ? "UP" : report.isReady() ? "DEGRADED" : "DOWN";
    Map<String, Object> body = new LinkedHashMap<>();
    body.put("status", status);
    body.put("checks", checks);
    return Response.json(report.isReady() ? 200 : 503, body);
  }
}
