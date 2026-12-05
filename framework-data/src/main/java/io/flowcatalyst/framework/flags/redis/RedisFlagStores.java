package io.flowcatalyst.framework.flags.redis;

import io.flowcatalyst.framework.flags.Flags;
import io.flowcatalyst.framework.flags.FlagsModule;
import io.flowcatalyst.framework.redis.RedisConnection;
import io.flowcatalyst.framework.redis.RedisConnections;
import java.time.InstantSource;
import org.jspecify.annotations.Nullable;

/** Factory for the Redis feature-flag driver ({@code redis}). */
public final class RedisFlagStores {

  public static final String DEFAULT_PREFIX = "fw:flags:";
  public static final int MAX_PREFIX_LENGTH = 100;

  private RedisFlagStores() {}

  /** Linear boot driver factory backed by the given {@link RedisConnection}. */
  public static Flags.BootDriverFactory driver(RedisConnection connection) {
    return driver(connection, DEFAULT_PREFIX);
  }

  /** Linear boot driver factory backed by the given {@link RedisConnection} and key prefix. */
  public static Flags.BootDriverFactory driver(RedisConnection connection, String prefix) {
    if (prefix.isBlank() || prefix.length() > MAX_PREFIX_LENGTH) {
      throw new IllegalArgumentException(
          "flagsredis: prefix must not be blank and at most 100 characters");
    }
    return (boot, definitions) -> {
      RedisFlagStore store = new RedisFlagStore(connection.client(), prefix, boot.clock());
      if (!definitions.isEmpty()) {
        store.syncDefinitions(definitions);
      }
      return new Flags.Driver(store, store, "redis");
    };
  }

  public static FlagsModule.DriverFactory redis() {
    return factory(null, DEFAULT_PREFIX);
  }

  public static FlagsModule.DriverFactory redis(String connection) {
    return factory(connection, DEFAULT_PREFIX);
  }

  public static FlagsModule.DriverFactory redis(@Nullable String connection, String prefix) {
    return factory(connection, prefix);
  }

  private static FlagsModule.DriverFactory factory(@Nullable String connection, String prefix) {
    if (prefix.isBlank() || prefix.length() > MAX_PREFIX_LENGTH) {
      throw new IllegalArgumentException("flagsredis: prefix must not be blank and at most 100 characters");
    }
    return (lookup, definitions) -> {
      RedisConnections conns = lookup.get(RedisConnections.class);
      RedisConnection chosen = connection == null ? conns.defaultInstance() : conns.get(connection);
      RedisFlagStore store = new RedisFlagStore(chosen.client(), prefix, lookup.get(InstantSource.class));
      if (!definitions.isEmpty()) {
        store.syncDefinitions(definitions);
      }
      return new FlagsModule.Driver(store, store, "redis");
    };
  }
}
