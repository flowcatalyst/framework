package io.flowcatalyst.framework.http;

import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.core.MonotonicClock;
import io.flowcatalyst.framework.core.Unavailability;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.pipeline.Middleware;
import io.flowcatalyst.framework.pipeline.Pipeline;
import java.util.ArrayList;
import java.util.List;
import java.util.Set;
import java.util.stream.Collectors;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Runs a request through the full pipeline: correlation id, error mapping, access log, global
 * middleware, routing, context resolution, route middleware, handler. Server adapters call
 * {@link #handle}; so does {@link TestClient}.
 */
public final class Dispatcher {

  private static final Logger LOG = LoggerFactory.getLogger(Dispatcher.class);

  private final Router router;
  private final @Nullable ContextResolver resolver;
  private final @Nullable SpaHandler spa;
  private final List<String> routeLines;
  private final Pipeline<Request, Response> pipeline;
  private final Pipeline<Request, Response> serverOwnPipeline;
  private final Set<String> serverOwn;
  private final DrainSignal drain = new DrainSignal();

  Dispatcher(
      Router router,
      List<Middleware<Request, Response>> global,
      @Nullable ContextResolver resolver,
      MonotonicClock clock,
      Metrics metrics,
      List<String> routeLines,
      @Nullable SpaHandler spa,
      @Nullable CorsPolicy cors,
      @Nullable Unavailability unavailability,
      Set<String> serverOwn) {
    this.router = router;
    this.resolver = resolver;
    this.spa = spa;
    this.routeLines = List.copyOf(routeLines);
    this.serverOwn = Set.copyOf(serverOwn);
    Unavailability detectors = unavailability != null ? unavailability : Unavailability.create();
    List<Middleware<Request, Response>> all = new ArrayList<>();
    all.add(FrameworkMiddleware.correlationId());
    if (cors != null) {
      all.add(Cors.middleware(cors)); // outside the error mapping: errors carry the headers too
    }
    all.add(FrameworkMiddleware.errorMapping(detectors));
    all.add(FrameworkMiddleware.accessLog(clock, metrics, detectors));
    // the server's own routes (health, metrics) run without the application's global middleware
    this.serverOwnPipeline = Pipeline.of(List.copyOf(all), this::route);
    all.addAll(global);
    this.pipeline = Pipeline.of(all, this::route);
  }

  /**
   * Tells requests that the server is draining. The HTTP server begins it when shutdown starts
   * (before its drain of in-flight requests); {@link Request#drain()} reaches it from a request.
   *
   * @return the signal
   */
  public DrainSignal drain() {
    return drain;
  }

  /**
   * Handles a request. Never throws: every failure becomes a response.
   *
   * @param request the request
   * @return the response; for HEAD requests the body is already dropped
   */
  public Response handle(Request request) {
    Response response;
    try {
      request.setDrain(drain);
      response =
          (serverOwn.contains(request.method() + " " + request.path()) ? serverOwnPipeline : pipeline)
              .handle(request);
    } catch (Exception | Error e) {
      LOG.error("unhandled failure outside the error mapping (correlation id {})", request.correlationId(), e);
      response =
          HttpErrors.error(500, "INTERNAL", "internal error")
              .header(FrameworkMiddleware.NOSNIFF_HEADER, "nosniff");
    }
    return request.method() == Method.HEAD ? response.withoutBody() : response;
  }

  /**
   * One line per route, for the start-up log.
   *
   * @return lines like {@code GET /orders/{id} (orders)}
   */
  public List<String> describeRoutes() {
    return routeLines;
  }

  private Response route(Request request) throws Exception {
    String path = request.path();
    if (!path.startsWith("/")) {
      tooLarge(request);
      throw new HttpException(404, "NOT_FOUND", "no route for this path");
    }
    List<String> segments = new ArrayList<>();
    try {
      for (String raw : path.substring(1).split("/", -1)) {
        segments.add(Percent.decode(raw, false));
      }
    } catch (HttpException e) {
      tooLarge(request); // an oversized body is answered 413 before a malformed path, as before routing
      throw e;
    }
    Router.Match match = router.match(request.method(), segments);
    if (match instanceof Router.Found f) {
      // the matched route's own body limit, if it has one, replaces the server's from here on
      request.bind(f.route().pattern().text(), f.params(), f.route().acceptsForms(), f.route().maxBodyBytes());
    }
    tooLarge(request);
    switch (match) {
      case Router.NotFound n -> {
        // the SPA is the router's fallback: consulted only when no route has this path
        SpaHandler s = spa;
        if (s == null) {
          throw new HttpException(404, "NOT_FOUND", "no route for this path");
        }
        return s.answer(request, segments);
      }
      case Router.MethodNotAllowed m -> {
        return HttpErrors.error(405, "METHOD_NOT_ALLOWED", "method not allowed for this path")
            .header("Allow", allow(m.allowed()));
      }
      case Router.Options o -> {
        return Response.noContent().header("Allow", allow(o.allowed()));
      }
      case Router.Found f -> {
        if (f.route().requiresContext()) {
          ContextResolver r = resolver;
          if (r == null) {
            throw new IllegalStateException("route requires a context but there is no resolver");
          }
          Context ctx = r.resolve(request);
          if (ctx == null) {
            throw new IllegalStateException("the ContextResolver returned null");
          }
          request.setContext(ctx.withCorrelationId(request.correlationId()));
        }
        return f.route().pipeline().handle(request);
      }
    }
  }

  private static void tooLarge(Request request) {
    if (request.declaredBodyTooLarge()) {
      throw new HttpException(413, "PAYLOAD_TOO_LARGE", "request body is too large");
    }
  }

  private static String allow(java.util.Set<Method> methods) {
    return methods.stream().map(Method::name).sorted().collect(Collectors.joining(", "));
  }
}
