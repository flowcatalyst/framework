package io.flowcatalyst.framework.flags.database;

import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.database.Database;
import io.flowcatalyst.framework.database.Databases;
import io.flowcatalyst.framework.database.MigrationSet;
import io.flowcatalyst.framework.flags.Flags;
import io.flowcatalyst.framework.flags.FlagsModule;
import java.time.InstantSource;
import org.jspecify.annotations.Nullable;

/** Factory for the PostgreSQL feature-flag driver ({@code database}). */
public final class DatabaseFlagStores {

  private DatabaseFlagStores() {}

  /** Declares the {@code flags} PostgreSQL migrations on an application for linear assembly. */
  public static void declare(FwApp app) {
    ClassLoader loader = DatabaseFlagStores.class.getClassLoader();
    if (loader == null) {
      throw new IllegalStateException("DatabaseFlagStores has no class loader");
    }
    app.module("flags-database")
        .contribute(MigrationSet.class, new MigrationSet("flags", loader, "db/migration/flags"));
  }

  /** Linear boot driver factory backed by the given {@link Database}. */
  public static Flags.BootDriverFactory driver(Database db) {
    return (boot, definitions) -> {
      db.requireTable("fw_feature_flags", "the database feature-flag store (call DatabaseFlagStores.declare(app))");
      DatabaseFlagStore store = new DatabaseFlagStore(db.dataSource(), boot.clock());
      if (!definitions.isEmpty()) {
        store.syncDefinitions(definitions);
      }
      return new Flags.Driver(store, store, "database");
    };
  }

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
