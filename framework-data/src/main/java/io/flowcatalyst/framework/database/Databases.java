package io.flowcatalyst.framework.database;

import io.flowcatalyst.framework.core.Boot;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.core.Instances;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.core.TracingSettings;
import java.util.Set;

/** The registry of named database instances. */
public final class Databases implements AutoCloseable {

  /** The module id. */
  public static final String ID = DatabaseModule.ID;

  private final Instances<Database> instances;

  Databases(Instances<Database> instances) {
    this.instances = instances;
  }

  /** Declares the {@code database} module on an application for linear assembly. */
  public static void declare(FwApp app) {
    app.module(ID);
  }

  /**
   * Builds all configured {@code database} instances, applies all declared {@link MigrationSet}s to
   * the default instance, registers {@code database:<name>} health checks, and closes pools on
   * shutdown.
   */
  public static Databases build(Boot boot) {
    Instances<Database> instances =
        Instances.build(
            Database.class,
            ID,
            "database",
            boot.config(),
            (name, section, built) ->
                DatabaseModule.createInstance(
                    name,
                    section,
                    boot.config().get(TracingSettings.DATABASE),
                    boot.metrics(),
                    boot.monotonicClock()));
    try {
      DatabaseModule.migrate(instances, boot.contributions(MigrationSet.class));
    } catch (StartupException e) {
      instances.close();
      throw e;
    }
    Databases databases = new Databases(instances);
    boot.onClose(ID, databases);
    for (String name : databases.names()) {
      Database db = databases.get(name);
      boot.health().add("database:" + name, db::ping);
    }
    return databases;
  }

  /**
   * Returns the named instance.
   *
   * @param name the instance name
   * @return the instance
   * @throws IllegalArgumentException naming the known instances when there is no such instance
   */
  public Database get(String name) {
    return instances.get(name);
  }

  /**
   * The default instance, the one migrations run on.
   *
   * @return the instance named by {@code database.default}, or the only instance
   * @throws IllegalStateException when no instance is configured
   */
  public Database defaultInstance() {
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
