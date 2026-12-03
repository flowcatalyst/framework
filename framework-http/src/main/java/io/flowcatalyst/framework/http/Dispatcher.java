package io.flowcatalyst.framework.http;

import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.context.ContextPlacement;
import io.flowcatalyst.framework.context.PrincipalKind;
import io.flowcatalyst.framework.core.MonotonicClock;
import io.flowcatalyst.framework.core.Unavailability;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.pipeline.Middleware;
import io.flowcatalyst.framework.pipeline.Pipeline;
import io.flowcatalyst.framework.trace.Attr;
import io.flowcatalyst.framework.trace.KeepReason;
import io.flowcatalyst.framework.trace.Kind;
import io.flowcatalyst.framework.trace.Origin;
import io.flowcatalyst.framework.trace.Span;
import io.flowcatalyst.framework.trace.SpanContext;
import io.flowcatalyst.framework.trace.TraceHeaders;
import java.time.Duration;
import java.time.Instant;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;
import java.util.Set;
import java.util.stream.Collectors;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Runs a request through the full pipeline: correlation id, error mapping, access log, global
 * middleware, routing, context resolution, route middleware, handler. Server adapters call
 * {@link #handle}; so does {@link TestClient}.
 *
 * <p>With {@link RequestTracing} the whole pipeline runs inside the request's {@code SERVER} span
 * (tracing contract, section 6.1), which is the active span of the handling thread.
 */
public final class Dispatcher {

  private static final Logger LOG = LoggerFactory.getLogger(Dispatcher.class);
  private static final String UNMATCHED = "<unmatched>";

  private final Router router;
  private final @Nullable ContextResolver resolver;
  private final @Nullable SpaHandler spa;
  private final List<String> routeLines;
  private final Pipeline<Request, Response> pipeline;
  private final Pipeline<Request, Response> serverOwnPipeline;
  private final Set<String> serverOwn;
  private final DrainSignal drain = new DrainSignal();
  private final RequestTracing tracing;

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
      Set<String> serverOwn,
      RequestTracing tracing) {
    this.tracing = tracing;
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
    Optional<SpanContext> caller =
        TraceHeaders.extract(
            request.headers(TraceHeaders.TRACEPARENT), request.headers(TraceHeaders.TRACESTATE));
    Span span =
        tracing
            .tracer()
            .root(Kind.SERVER, request.method() + " " + UNMATCHED, origin(caller));
    request.setSpan(span, caller.isPresent() && caller.get().sampled());
    // as the request began: what a keep rule adds later is on the handler's outgoing calls
    String traceparent = span.context().map(SpanContext::traceparent).orElse(null);
    Response response = span.call(() -> piped(request));
    if (traceparent != null) {
      response = response.header(TraceHeaders.TRACEPARENT, traceparent);
    }
    return ending(span, request, response);
  }

  /**
   * A caller's trace is continued, its sampled flag not yet trusted. A delivery long after its
   * outbox row was written starts a new trace that links back (tracing contract, section 5).
   */
  private Origin origin(Optional<SpanContext> caller) {
    if (caller.isEmpty()) {
      return Origin.none();
    }
    SpanContext from = caller.get();
    Optional<Instant> written = TraceHeaders.writtenAt(from.state());
    if (written.isPresent()
        && Duration.between(written.get(), tracing.clock().instant())
                .compareTo(TraceHeaders.LATE_AFTER)
            > 0) {
      return Origin.linkedTo(from, false);
    }
    return Origin.childOf(from, false);
  }

  private Response piped(Request request) {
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
   * Names the request's span for its route, records how it was answered and ends it. Only a 5xx is
   * an error: a 4xx is an outcome. The message is the status and never an exception's text, which
   * the log line carries beside the trace id.
   *
   * <p>A streamed body is written by the server after this method returns, so its span stays open
   * and bound while the body is written and ends when the writing ends. A stream of server-sent
   * events is long by design and exempt from the slow rule.
   */
  private static Response ending(Span span, Request request, Response response) {
    String method = request.method().name();
    String pattern = request.routePattern();
    String route = pattern == null ? UNMATCHED : pattern;
    int status = response.status();
    span.name(method + " " + route);
    span.set(
        Attr.string("http.request.method", method),
        Attr.string("http.route", route),
        Attr.integer("http.response.status_code", status));
    if (status >= 500) {
      span.failWith("answered " + status, null);
    }
    if (!(response.body() instanceof Response.Body.Stream stream) || span.context().isEmpty()) {
      span.end();
      return response;
    }
    String type = response.contentType();
    if (type != null && type.toLowerCase(java.util.Locale.ROOT).startsWith("text/event-stream")) {
      span.stream();
    }
    StreamBody writer = stream.writer();
    return response.withBody(
        new Response.Body.Stream(
            out -> {
              try {
                span.run(() -> writer.writeTo(out));
              } catch (RuntimeException | Error e) {
                if (!(e instanceof ClientDisconnectedException)) {
                  span.failWith("the stream failed", e);
                }
                throw e;
              } finally {
                span.end();
              }
            }));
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
          Context placed = ctx.withCorrelationId(request.correlationId());
          request.setContext(placed);
          traced(request, placed);
        }
        return f.route().pipeline().handle(request);
      }
    }
  }

  /**
   * Places the resolved context beside the request's span and applies the two keep rules that need
   * to know the caller: a service account is a verified caller, and a caller holding the
   * permission may ask for its trace to be kept (tracing contract, section 7).
   */
  private void traced(Request request, Context context) {
    Span span = request.span();
    if (context.principalKind() == PrincipalKind.SERVICE) {
      request.trustCaller();
    }
    String keep = tracing.keepPermission();
    if (keep != null
        && "1".equals(request.header(RequestTracing.KEEP_HEADER))
        && context.hasPermission(keep)) {
      span.keep(KeepReason.ASKED);
    }
    ContextPlacement.place(span, context);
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
