package io.flowcatalyst.framework.http.vertx;

import io.flowcatalyst.framework.core.MonotonicClock;
import io.flowcatalyst.framework.http.ClientDisconnectedException;
import io.flowcatalyst.framework.http.Dispatcher;
import io.flowcatalyst.framework.http.HttpErrors;
import io.flowcatalyst.framework.http.HttpServer;
import io.flowcatalyst.framework.http.Method;
import io.flowcatalyst.framework.http.RawRequest;
import io.flowcatalyst.framework.http.Request;
import io.flowcatalyst.framework.http.Response;
import io.vertx.core.Vertx;
import io.vertx.core.VertxOptions;
import io.vertx.core.buffer.Buffer;
import io.vertx.core.http.HttpServerOptions;
import io.vertx.core.http.HttpServerRequest;
import io.vertx.core.http.HttpServerResponse;
import io.vertx.core.http.HttpVersion;
import io.vertx.core.net.SocketAddress;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.locks.LockSupport;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Vert.x 5 + virtual threads HTTP server. Netty event loops handle socket I/O and backpressure
 * while every request executes on a dedicated virtual thread so {@code ScopedValue} tracing and
 * blocking JDBC calls stay clean.
 */
public final class VertxHttpServer implements HttpServer {

  private static final Logger LOG = LoggerFactory.getLogger(VertxHttpServer.class);
  private static final int REQUEST_QUEUE_CHUNKS = 32;

  private final String host;
  private final int requestedPort;
  private final long maxBodyBytes;
  private final int maxConnections;
  private final Duration requestTimeout;
  private final @Nullable Duration configuredGrace;
  private Duration shutdownGrace = Duration.ZERO;
  private final MonotonicClock clock;

  private final AtomicBoolean draining = new AtomicBoolean();
  private final AtomicInteger activeConnections = new AtomicInteger();
  private final Set<Thread> inFlight = ConcurrentHashMap.newKeySet();
  private final List<Runnable> beforeDrain = new CopyOnWriteArrayList<>();

  private @Nullable Vertx vertx;
  private io.vertx.core.http.@Nullable HttpServer server;
  private @Nullable ExecutorService executor;
  private volatile int boundPort;

  VertxHttpServer(
      String host,
      int port,
      long maxBodyBytes,
      int maxConnections,
      Duration requestTimeout,
      @Nullable Duration shutdownGrace,
      MonotonicClock clock) {
    this.host = host;
    this.requestedPort = port;
    this.maxBodyBytes = maxBodyBytes;
    this.maxConnections = maxConnections;
    this.requestTimeout = requestTimeout;
    this.configuredGrace = shutdownGrace;
    this.clock = clock;
  }

  @Override
  public int port() {
    if (server == null || boundPort <= 0) {
      throw new IllegalStateException("the HTTP server is not listening");
    }
    return boundPort;
  }

  @Override
  public boolean isDraining() {
    return draining.get();
  }

  @Override
  public void beforeDrain(Runnable action) {
    beforeDrain.add(action);
  }

  void start(Dispatcher dispatcher, Duration defaultGrace) {
    Duration configured = configuredGrace;
    this.shutdownGrace = configured != null ? configured : defaultGrace;
    Vertx v =
        Vertx.vertx(
            new VertxOptions()
                .setPreferNativeTransport(true));
    ExecutorService exec =
        Executors.newThreadPerTaskExecutor(Thread.ofVirtual().name("http-vertx-", 0).factory());

    int idleSeconds = (int) Math.max(1L, Math.min(Integer.MAX_VALUE, requestTimeout.toSeconds()));
    HttpServerOptions options =
        new HttpServerOptions()
            .setHost(host)
            .setPort(requestedPort)
            .setIdleTimeout(idleSeconds)
            .setIdleTimeoutUnit(TimeUnit.SECONDS)
            .setHandle100ContinueAutomatically(true);

    io.vertx.core.http.HttpServer s = v.createHttpServer(options);
    if (maxConnections > 0) {
      s.connectionHandler(
          conn -> {
            if (activeConnections.incrementAndGet() > maxConnections) {
              activeConnections.decrementAndGet();
              conn.close();
              return;
            }
            conn.closeHandler(ignored -> activeConnections.decrementAndGet());
          });
    }
    s.requestHandler(
        req -> {
          req.pause();
          exec.execute(() -> handle(req, dispatcher));
        });

    try {
      io.vertx.core.http.HttpServer started =
          s.listen().toCompletionStage().toCompletableFuture().get(30, TimeUnit.SECONDS);
      this.vertx = v;
      this.server = started;
      this.executor = exec;
      this.boundPort = started.actualPort();
      LOG.info("HTTP server (Vert.x) listening on {}:{}", host, boundPort);
    } catch (Exception e) {
      exec.close();
      try {
        v.close().toCompletionStage().toCompletableFuture().get(5, TimeUnit.SECONDS);
      } catch (Exception suppressed) {
        e.addSuppressed(suppressed);
      }
      throw new IllegalStateException(
          "cannot listen on " + host + ":" + requestedPort + ": " + rootMessage(e), e);
    }
  }

  void stop() {
    if (draining.compareAndSet(false, true)) {
      runBeforeDrain();
    }
    io.vertx.core.http.HttpServer s = server;
    Vertx v = vertx;
    ExecutorService exec = executor;
    if (s == null || v == null) {
      return;
    }
    long deadline = clock.nanos() + shutdownGrace.toNanos();
    while (!inFlight.isEmpty() && clock.nanos() < deadline) {
      LockSupport.parkNanos(5_000_000L);
    }
    if (!inFlight.isEmpty()) {
      LOG.warn(
          "{} request(s) still running after the {} grace period; interrupting",
          inFlight.size(),
          shutdownGrace);
      for (Thread t : inFlight) {
        t.interrupt();
      }
    }
    try {
      s.close().toCompletionStage().toCompletableFuture().get(5, TimeUnit.SECONDS);
    } catch (Exception e) {
      LOG.warn("error closing Vert.x HTTP server", e);
    }
    try {
      v.close().toCompletionStage().toCompletableFuture().get(5, TimeUnit.SECONDS);
    } catch (Exception e) {
      LOG.warn("error closing Vert.x instance", e);
    }
    if (exec != null) {
      exec.close();
    }
    server = null;
    vertx = null;
    executor = null;
  }

  private void runBeforeDrain() {
    for (Runnable action : beforeDrain) {
      try {
        action.run();
      } catch (RuntimeException e) {
        LOG.warn("a before-drain action failed; the shutdown goes on", e);
      }
    }
  }

  private void handle(HttpServerRequest req, Dispatcher dispatcher) {
    Thread self = Thread.currentThread();
    inFlight.add(self);
    try {
      Response out = respond(req, dispatcher);
      write(req, out);
    } catch (ClientDisconnectedException ignored) {
      // client closed connection
    } catch (Throwable t) {
      LOG.debug("HTTP request failed while writing response", t);
      HttpServerResponse resp = req.response();
      if (!resp.headWritten() && !resp.ended()) {
        resp.setStatusCode(500).end();
      } else if (!resp.ended()) {
        resp.reset();
      }
    } finally {
      inFlight.remove(self);
      Thread.interrupted();
    }
  }

  private Response respond(HttpServerRequest req, Dispatcher dispatcher) {
    if (draining.get()) {
      req.resume();
      return HttpErrors.error(503, "UNAVAILABLE", "the server is shutting down")
          .header("Connection", "close")
          .header("X-Content-Type-Options", "nosniff");
    }
    Method method = Method.parse(req.method().name());
    if (method == null) {
      req.resume();
      return HttpErrors.error(405, "METHOD_NOT_ALLOWED", "method not allowed")
          .header("Allow", "DELETE, GET, HEAD, OPTIONS, PATCH, POST, PUT")
          .header("X-Content-Type-Options", "nosniff");
    }
    Map<String, List<String>> headers = new LinkedHashMap<>();
    for (Map.Entry<String, String> h : req.headers()) {
      headers.computeIfAbsent(h.getKey(), k -> new ArrayList<>()).add(h.getValue());
    }
    long contentLength = -1L;
    String cl = req.getHeader("Content-Length");
    if (cl != null) {
      try {
        contentLength = Long.parseLong(cl.trim());
      } catch (NumberFormatException ignored) {
        // leave unknown
      }
    }
    String rawPath = req.path();
    String path = rawPath == null ? "/" : rawPath;
    String query = req.query();
    InputStream body = new VertxRequestInputStream(req);
    RawRequest raw =
        new RawRequest(
            method,
            path,
            query,
            headers,
            body,
            contentLength,
            maxBodyBytes,
            protocol(req.version()),
            remoteAddress(req));
    Response response = dispatcher.handle(Request.of(raw));
    if (response.status() == 413) {
      response = response.header("Connection", "close");
    }
    return response;
  }

  private void write(HttpServerRequest req, Response out) throws Exception {
    HttpServerResponse resp = req.response();
    resp.setStatusCode(out.status());
    for (Response.Header h : out.headers()) {
      resp.headers().add(h.name(), h.value());
    }
    switch (out.body()) {
      case Response.Body.Empty e -> {
        if (out.status() != 204 && out.status() != 304 && out.header("Content-Length") == null) {
          resp.putHeader("Content-Length", "0");
        }
        resp.end();
      }
      case Response.Body.Bytes b -> {
        byte[] content = b.content();
        resp.putHeader("Content-Length", String.valueOf(content.length));
        resp.end(Buffer.buffer(content));
      }
      case Response.Body.Stream s -> {
        resp.setChunked(true);
        try (VertxResponseOutputStream os = new VertxResponseOutputStream(resp)) {
          if (!out.writeBody(os)) {
            throw new ClientDisconnectedException(new IOException("client disconnected"));
          }
          os.flush();
        }
      }
    }
  }

  private static String protocol(@Nullable HttpVersion version) {
    if (version == null) {
      return "HTTP/1.1";
    }
    return switch (version) {
      case HTTP_1_0 -> "HTTP/1.0";
      case HTTP_1_1 -> "HTTP/1.1";
      case HTTP_2 -> "HTTP/2.0";
      default -> version.name();
    };
  }

  private static @Nullable String remoteAddress(HttpServerRequest req) {
    SocketAddress addr = req.remoteAddress();
    if (addr == null) {
      return null;
    }
    return addr.hostAddress();
  }

  private static String rootMessage(Throwable t) {
    Throwable r = t;
    while (r.getCause() != null && !r.getCause().equals(r)) {
      r = r.getCause();
    }
    String m = r.getMessage();
    return m == null ? r.getClass().getSimpleName() : m;
  }

  /**
   * Bounded backpressure-aware {@link InputStream} bridging Vert.x {@link HttpServerRequest}
   * chunks onto a virtual thread using {@code pause()}/{@code resume()}.
   */
  private static final class VertxRequestInputStream extends InputStream {
    private static final Object EOF = new Object();

    private final HttpServerRequest request;
    private final LinkedBlockingQueue<Object> queue = new LinkedBlockingQueue<>();
    private final AtomicBoolean started = new AtomicBoolean();
    private final AtomicBoolean paused = new AtomicBoolean();
    private byte @Nullable [] current;
    private int pos;
    private boolean eof;

    VertxRequestInputStream(HttpServerRequest request) {
      this.request = request;
    }

    private void ensureStarted() {
      if (!started.compareAndSet(false, true)) {
        return;
      }
      if (request.isEnded()) {
        queue.offer(EOF);
        return;
      }
      request.handler(
          buf -> {
            byte[] bytes = buf.getBytes();
            if (bytes.length == 0) {
              return;
            }
            queue.offer(bytes);
            if (queue.size() >= REQUEST_QUEUE_CHUNKS / 2 && paused.compareAndSet(false, true)) {
              request.pause();
            }
          });
      request.endHandler(ignored -> queue.offer(EOF));
      request.exceptionHandler(queue::offer);
      if (!request.isEnded()) {
        try {
          request.resume();
        } catch (IllegalStateException ignored) {
          // request ended concurrently
        }
      }
    }

    @Override
    public int read() throws IOException {
      byte[] b = new byte[1];
      int n = read(b, 0, 1);
      return n < 0 ? -1 : (b[0] & 0xff);
    }

    @Override
    public int read(byte[] b, int off, int len) throws IOException {
      if (len == 0) {
        return 0;
      }
      if (eof) {
        return -1;
      }
      ensureStarted();
      while (current == null || pos >= current.length) {
        Object next;
        try {
          next = queue.take();
        } catch (InterruptedException e) {
          Thread.currentThread().interrupt();
          throw new IOException("interrupted reading request body", e);
        }
        if (queue.size() <= REQUEST_QUEUE_CHUNKS / 4
            && paused.compareAndSet(true, false)
            && !request.isEnded()) {
          try {
            request.resume();
          } catch (IllegalStateException ignored) {
            // request ended concurrently
          }
        }
        if (next == EOF) {
          eof = true;
          return -1;
        }
        if (next instanceof Throwable t) {
          eof = true;
          throw new IOException("request body read failed", t);
        }
        current = (byte[]) next;
        pos = 0;
      }
      int available = current.length - pos;
      int toCopy = Math.min(len, available);
      System.arraycopy(current, pos, b, off, toCopy);
      pos += toCopy;
      return toCopy;
    }
  }

  /**
   * Backpressure-aware {@link OutputStream} bridging blocking {@link StreamBody} / SSE writes onto
   * Vert.x {@link HttpServerResponse} with {@code writeQueueFull()}/{@code drainHandler()} and
   * {@code closeHandler()}.
   */
  private static final class VertxResponseOutputStream extends OutputStream {
    private final HttpServerResponse response;
    private final AtomicBoolean closed = new AtomicBoolean();
    private volatile boolean disconnected;

    VertxResponseOutputStream(HttpServerResponse response) {
      this.response = response;
      response.closeHandler(ignored -> disconnected = true);
      response.exceptionHandler(ignored -> disconnected = true);
    }

    @Override
    public void write(int b) throws IOException {
      write(new byte[] {(byte) b}, 0, 1);
    }

    @Override
    public void write(byte[] b, int off, int len) throws IOException {
      if (len == 0) {
        return;
      }
      checkConnected();
      byte[] copy = new byte[len];
      System.arraycopy(b, off, copy, 0, len);
      CompletableFuture<Void> done = new CompletableFuture<>();
      response
          .write(Buffer.buffer(copy))
          .onComplete(
              ar -> {
                if (ar.succeeded()) {
                  done.complete(null);
                } else {
                  disconnected = true;
                  done.completeExceptionally(ar.cause());
                }
              });
      try {
        done.get();
      } catch (InterruptedException e) {
        Thread.currentThread().interrupt();
        throw new ClientDisconnectedException(e);
      } catch (Exception e) {
        throw new ClientDisconnectedException(e);
      }
      if (response.writeQueueFull()) {
        CompletableFuture<Void> drained = new CompletableFuture<>();
        response.drainHandler(ignored -> drained.complete(null));
        if (!response.writeQueueFull() || disconnected) {
          drained.complete(null);
        }
        try {
          drained.get(30, TimeUnit.SECONDS);
        } catch (InterruptedException e) {
          Thread.currentThread().interrupt();
          throw new ClientDisconnectedException(e);
        } catch (Exception e) {
          throw new ClientDisconnectedException(e);
        }
      }
    }

    @Override
    public void flush() throws IOException {
      checkConnected();
    }

    @Override
    public void close() {
      if (closed.compareAndSet(false, true) && !response.ended() && !disconnected) {
        response.end();
      }
    }

    private void checkConnected() throws IOException {
      if (disconnected || response.closed() || response.ended()) {
        throw new ClientDisconnectedException(new IOException("client disconnected"));
      }
    }
  }
}
