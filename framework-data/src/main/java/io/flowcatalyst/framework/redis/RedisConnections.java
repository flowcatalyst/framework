package io.flowcatalyst.framework.redis;

import io.flowcatalyst.framework.core.Boot;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.core.Instances;
import java.util.Set;

/** The registry of named Redis connections. */
public final class RedisConnections implements AutoCloseable {

  /** The module id. */
  public static final String ID = RedisModule.ID;

  private final Instances<RedisConnection> instances;

  RedisConnections(Instances<RedisConnection> instances) {
    this.instances = instances;
  }

  /** Declares the {@code redis} module on an application for linear assembly. */
  public static void declare(FwApp app) {
    app.module(ID);
  }

  /** Builds all configured {@code redis} instances, registers health checks, and closes pools on shutdown. */
  public static RedisConnections build(Boot boot) {
    Instances<RedisConnection> instances =
        Instances.build(
            RedisConnection.class,
            ID,
            "redis",
            boot.config(),
            (name, section, built) ->
                RedisModule.createInstance(name, section, boot.monotonicClock(), boot.metrics()));
    RedisConnections connections = new RedisConnections(instances);
    boot.onClose(ID, connections);
    for (String name : connections.names()) {
      RedisConnection connection = connections.get(name);
      boot.health().add("redis:" + name, connection::ping);
    }
    return connections;
  }

  /**
   * Returns the named connection.
   *
   * @param name the instance name
   * @return the connection
   * @throws IllegalArgumentException naming the known instances when there is no such instance
   */
  public RedisConnection get(String name) {
    return instances.get(name);
  }

  /**
   * The default connection.
   *
   * @return the instance named by {@code redis.default}, or the only instance
   * @throws IllegalStateException when no instance is configured
   */
  public RedisConnection defaultInstance() {
    return instances.defaultInstance();
  }

  /**
   * The configured instance names.
   *
   * @return names in configuration order
   */
  public Set<String> names() {
    return instances.names();
  }

  /** Closes every pool. */
  @Override
  public void close() {
    instances.close();
  }
}
