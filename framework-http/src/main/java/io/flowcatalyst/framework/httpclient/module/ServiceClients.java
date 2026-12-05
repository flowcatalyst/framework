package io.flowcatalyst.framework.httpclient.module;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.config.ConfigException;
import io.flowcatalyst.framework.config.InstanceConfig;
import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.core.Boot;
import io.flowcatalyst.framework.core.Criticality;
import io.flowcatalyst.framework.core.Declarer;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.core.Health;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.httpclient.Circuit;
import io.flowcatalyst.framework.httpclient.HttpClients;
import io.flowcatalyst.framework.httpclient.ServiceClient;
import io.flowcatalyst.framework.httpclient.ServiceOptions;
import io.flowcatalyst.framework.metrics.Metrics;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.locks.ReentrantLock;
import java.util.function.Function;
import java.util.regex.Pattern;
import org.jspecify.annotations.Nullable;

/**
 * The configured service clients, by name, plus clients registered in code. Provided by {@link
 * HttpClientModule}.
 *
 * <pre>{@code
 * ServiceClient billing = app.get(ServiceClients.class).get("billing", ctx);
 * }</pre>
 */
public final class ServiceClients {

  /** The header the context's correlation id travels in. */
  public static final String CORRELATION_HEADER = "X-Correlation-Id";

  private final HttpClients engine;
  private final ClientMetrics metrics;
  private final ReentrantLock lock = new ReentrantLock();
  private final Map<String, ServiceClient> clients;
  private final Map<String, ClientMetrics.Scoped> registered = new HashMap<>();
  private final @Nullable Health health;
  /** The breaker of each client that has one, by name; read by that client's health check. */
  private final Map<String, Circuit> circuits = new HashMap<>();
  /** Names whose health check exists: Health has no removal, so a check is added once per name. */
  private final Set<String> checked = new HashSet<>();

  ServiceClients(
      HttpClients engine, ClientMetrics metrics, Map<String, ServiceClient> configured, @Nullable Health health) {
    this.engine = engine;
    this.metrics = metrics;
    this.health = health;
    this.clients = new LinkedHashMap<>(configured);
    configured.forEach(this::watch);
  }

  /**
   * Gives a client that has a breaker its metric series (at 0) and its informational health check
   * {@code http-client:<name>}: UP while closed, DOWN with the reason {@code circuit open} or
   * {@code circuit half-open} otherwise. Never critical (resilience contract, section 1.7).
   */
  private void watch(String name, ServiceClient client) {
    Circuit circuit = client.circuit();
    if (!circuit.enabled()) {
      return;
    }
    lock.lock();
    try {
      circuits.put(name, circuit);
      metrics.track(name);
      Health h = health;
      if (h != null && checked.add(name)) {
        h.add("http-client:" + name, () -> check(name), Criticality.INFORMATIONAL);
      }
    } finally {
      lock.unlock();
    }
  }

  /** The health check body: the current client's breaker; a removed client reports up. */
  private void check(String name) throws CircuitException {
    Circuit circuit;
    lock.lock();
    try {
      circuit = circuits.get(name);
    } finally {
      lock.unlock();
    }
    if (circuit == null) {
      return;
    }
    switch (circuit.state()) {
      case OPEN -> throw new CircuitException("circuit open");
      case HALF_OPEN -> throw new CircuitException("circuit half-open");
      case CLOSED -> {
        // up
      }
    }
  }

  /** Why a client's health check is down; its message is the reason. */
  private static final class CircuitException extends Exception {
    private static final long serialVersionUID = 1L;

    CircuitException(String message) {
      super(message);
    }
  }

  /**
   * A registry with no configured clients, built without an application: for unit tests of code
   * that registers clients in code ({@link #register}, {@link #replace}, {@link #registerScoped})
   * and for tools that run outside the framework. Behaves exactly as the one the module provides.
   *
   * <pre>{@code
   * ServiceClients clients = ServiceClients.create(HttpClients.create(), Metrics.memory(1000, MonotonicClock.system()));
   * }</pre>
   *
   * @param engine the HTTP engine the clients are built on
   * @param metrics where client metrics go ({@code Metrics.memory(...)} in tests)
   * @return an empty registry
   */
  /** Declares {@code http-client} engine settings on an application for linear assembly. */
  public static void declare(FwApp app) {
    Declarer d = app.module(HttpClientModule.ID);
    d.claimComponent("http-client");
    d.declare(HttpClientModule.EVENT_LOOPS);
    d.declare(HttpClientModule.MAX_CONNECTIONS_PER_HOST);
  }

  /** Starts a linear builder for {@link ServiceClients}. */
  public static Builder builder(Boot boot) {
    return new Builder(boot);
  }

  /** Linear builder for {@link ServiceClients}. */
  public static final class Builder {
    private static final String SECTION = "http-clients";
    private static final Pattern NAME = Pattern.compile("[a-z][a-z0-9-]*");

    private final Boot boot;
    private final Map<String, Function<Config, HttpClientOptions>> clients = new LinkedHashMap<>();

    private Builder(Boot boot) {
      this.boot = boot;
    }

    public Builder client(String name, HttpClientOptions options) {
      return client(name, config -> options);
    }

    public Builder client(String name, Function<Config, HttpClientOptions> options) {
      if (name.length() > 100 || !NAME.matcher(name).matches()) {
        throw new IllegalArgumentException(
            "client name must match [a-z][a-z0-9-]*, was '" + name + "'");
      }
      if (clients.putIfAbsent(name, options) != null) {
        throw new IllegalArgumentException("client '" + name + "' is already given");
      }
      return this;
    }

    public ServiceClients build() {
      Config config = boot.config();
      HttpClientModule.Engine eng = HttpClientModule.engine(config);
      HttpClients engine =
          boot.onClose(
              HttpClientModule.ID,
              HttpClients.create(
                  new HttpClients.Settings(
                      eng.eventLoops(),
                      eng.maxConnectionsPerHost(),
                      boot.monotonicClock()::nanos,
                      boot.clock())));
      ClientMetrics metrics = new ClientMetrics(boot.metrics());
      InstanceConfig top = config.section(SECTION);
      InstanceConfig instances = top.section("instances");
      List<Problem> problems = new ArrayList<>();
      for (String stray : top.keys()) {
        if (!stray.equals("instances")) {
          problems.add(
              new Problem(
                  HttpClientModule.ID,
                  SECTION + "." + stray,
                  top.sourceOf(stray),
                  "unknown key",
                  null));
        }
      }
      for (String configured : instances.keys()) {
        if (!clients.containsKey(configured)) {
          problems.add(
              Problem.of(
                  HttpClientModule.ID,
                  SECTION + ".instances." + configured,
                  "no client named '"
                      + configured
                      + "' in code: name it with ServiceClients.builder(boot).client(\""
                      + configured
                      + "\", ...) or delete the section; named: "
                      + (clients.isEmpty() ? "(none)" : String.join(", ", clients.keySet()))));
        }
      }
      Map<String, ServiceClient> built = new LinkedHashMap<>();
      for (Map.Entry<String, Function<Config, HttpClientOptions>> e : clients.entrySet()) {
        String name = e.getKey();
        String path = SECTION + ".instances." + name;
        InstanceConfig section = instances.section(name);
        try {
          ServiceOptions options =
              HttpClientModule.serviceOptions(name, e.getValue().apply(config), section);
          built.put(name, engine.service(HttpClientModule.observed(options, metrics)));
        } catch (ConfigException ce) {
          problems.add(
              new Problem(
                  HttpClientModule.ID,
                  ce.problem().key(),
                  ce.problem().source(),
                  ce.problem().message(),
                  null));
        } catch (RuntimeException re) {
          problems.add(
              new Problem(
                  HttpClientModule.ID, path, null, "client '" + name + "': " + re.getMessage(), re));
        }
        for (String unknown : section.unreadKeys()) {
          problems.add(
              new Problem(
                  HttpClientModule.ID,
                  path + "." + unknown,
                  section.sourceOf(unknown),
                  "unknown key for client '"
                      + name
                      + "' (its ClientAuth reads only its own credentials)",
                  null));
        }
      }
      if (!problems.isEmpty()) {
        throw new StartupException(problems);
      }
      boot.unavailability().add(HttpClientModule::unavailable);
      return new ServiceClients(engine, metrics, built, boot.health());
    }
  }

  public static ServiceClients create(HttpClients engine, Metrics metrics) {
    return new ServiceClients(engine, new ClientMetrics(metrics), Map.of(), null);
  }

  /**
   * A client by name.
   *
   * @param name the instance name under {@code http-clients.instances}, or a registered name
   * @return the client
   * @throws IllegalArgumentException when there is no such client
   */
  public ServiceClient get(String name) {
    lock.lock();
    try {
      ServiceClient client = clients.get(name);
      if (client == null) {
        throw new IllegalArgumentException(
            "no service client named '" + name + "'; known: " + String.join(", ", clients.keySet()));
      }
      return client;
    } finally {
      lock.unlock();
    }
  }

  /**
   * A client by name that sends the context's correlation id ({@value #CORRELATION_HEADER}) on
   * every request. Nothing else from the context is sent.
   *
   * @param name the client's name
   * @param context the context of the work making the calls
   * @return the client
   */
  public ServiceClient get(String name, Context context) {
    return get(name).withHeaders(Map.of(CORRELATION_HEADER, context.correlationId().value()));
  }

  /**
   * Adds a client built in code, for example one authenticated with the platform's token. Its
   * attempts are recorded in the client metrics; the options' own observer is replaced.
   *
   * @param options the service
   * @return the client
   * @throws IllegalArgumentException when the name is taken
   */
  public ServiceClient register(ServiceOptions options) {
    ClientMetrics.Scoped observer = metrics.scoped();
    ServiceClient client = engine.service(HttpClientModule.observed(options, observer));
    lock.lock();
    try {
      if (clients.putIfAbsent(options.name(), client) != null) {
        throw new IllegalArgumentException("service client '" + options.name() + "' already exists");
      }
      registered.put(options.name(), observer);
      watch(options.name(), client);
    } finally {
      lock.unlock();
    }
    return client;
  }

  /**
   * Adds a client built in code, or swaps the registered client of that name for a new one (for
   * example when a route's endpoint or credentials changed). The previous client is
   * {@linkplain #unregister(String) unregistered}.
   *
   * @param options the service
   * @return the new client
   * @throws IllegalArgumentException when the name belongs to a configured client
   */
  public ServiceClient replace(ServiceOptions options) {
    ClientMetrics.Scoped observer = metrics.scoped();
    ServiceClient client = engine.service(HttpClientModule.observed(options, observer));
    String name = options.name();
    lock.lock();
    try {
      if (clients.containsKey(name) && !registered.containsKey(name)) {
        throw new IllegalArgumentException("service client '" + name + "' is configured and cannot be replaced");
      }
      unregister(name);
      clients.put(name, client);
      registered.put(name, observer);
      watch(name, client);
    } finally {
      lock.unlock();
    }
    return client;
  }

  /**
   * Removes a client added with {@link #register} or {@link #replace}, and its client metrics
   * series (the {@code service} label value), so per-route or per-tenant clients do not
   * accumulate. Calls already in flight finish normally; a reference still held keeps working but
   * is no longer measured, and {@link #get(String)} no longer finds it. The shared connection pool
   * belongs to the engine and is untouched. Configured clients cannot be removed.
   *
   * @param name the client's name
   * @return true when a registered client was removed, false when there was none by that name
   * @throws IllegalArgumentException when the name is a configured client
   */
  public boolean unregister(String name) {
    lock.lock();
    try {
      ClientMetrics.Scoped observer = registered.remove(name);
      if (observer == null) {
        if (clients.containsKey(name)) {
          throw new IllegalArgumentException("service client '" + name + "' is configured and cannot be removed");
        }
        return false;
      }
      clients.remove(name);
      circuits.remove(name);
      observer.close(name);
      return true;
    } finally {
      lock.unlock();
    }
  }

  /**
   * Registers a client that is removed when the returned handle is closed.
   *
   * <pre>{@code
   * try (ServiceClients.Registration r = clients.registerScoped(options)) {
   *   r.client().get("/ping").send();
   * }
   * }</pre>
   *
   * @param options the service
   * @return the handle; closing it unregisters the client (closing twice is harmless)
   * @throws IllegalArgumentException when the name is taken
   */
  public Registration registerScoped(ServiceOptions options) {
    return new Registration(this, options.name(), register(options));
  }

  /** A registered client that unregisters itself on {@link #close()}. */
  public static final class Registration implements AutoCloseable {
    private final ServiceClients owner;
    private final String name;
    private final ServiceClient client;

    private Registration(ServiceClients owner, String name, ServiceClient client) {
      this.owner = owner;
      this.name = name;
      this.client = client;
    }

    /**
     * The client.
     *
     * @return the client
     */
    public ServiceClient client() {
      return client;
    }

    /** Unregisters the client, only if it is still this registration's (not replaced meanwhile). */
    @Override
    public void close() {
      owner.lock.lock();
      try {
        if (owner.clients.get(name) == client) {
          owner.unregister(name);
        }
      } finally {
        owner.lock.unlock();
      }
    }
  }

  /**
   * The names of every client.
   *
   * @return names, configured first
   */
  public Set<String> names() {
    lock.lock();
    try {
      return Set.copyOf(clients.keySet());
    } finally {
      lock.unlock();
    }
  }
}
