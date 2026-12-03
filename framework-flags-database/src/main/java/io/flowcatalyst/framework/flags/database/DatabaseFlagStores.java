package io.flowcatalyst.framework.flags.database;

import io.flowcatalyst.framework.database.Database;
import io.flowcatalyst.framework.database.Databases;
import io.flowcatalyst.framework.flags.FlagsModule;
import java.time.InstantSource;
import org.jspecify.annotations.Nullable;

/** Factory for the PostgreSQL feature-flag driver ({@code database}). */
public final class DatabaseFlagStores {

  private DatabaseFlagStores() {}

  /** Uses the default database instance. */
  public static FlagsModule.DriverFactory database() {
    return factory(null);
  }

  /** Uses a named database instance (table {@code fw_feature_flags} must already exist). */
  public static FlagsModule.DriverFactory database(String instance) {
    return factory(instance);
  }

  private static FlagsModule.DriverFactory factory(@Nullable String instance) {
    return (lookup, definitions) -> {
      Databases dbs = lookup.get(Databases.class);
      Database db = instance == null ? dbs.defaultInstance() : dbs.get(instance);
      db.requireTable("fw_feature_flags", "the database feature-flag store (list FlagsDatabaseModule)");
      DatabaseFlagStore store = new DatabaseFlagStore(db.dataSource(), lookup.get(InstantSource.class));
      if (!definitions.isEmpty()) {
        store.syncDefinitions(definitions);
      }
      return new FlagsModule.Driver(store, store, "database");
    };
  }
}
