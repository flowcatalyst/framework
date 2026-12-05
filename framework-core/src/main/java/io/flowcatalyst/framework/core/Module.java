package io.flowcatalyst.framework.core;

import java.util.Objects;
import org.jspecify.annotations.Nullable;

/**
 * A unit of the application: it declares what it needs and provides during {@link #register},
 * then does its work in {@link #boot}.
 *
 * <p>Ids are lowercase, match {@code [a-z][a-z0-9-]*} and are unique in an application. Small
 * modules can be created inline with {@link #of}, {@link #onBoot} or {@link #builder} instead of
 * declaring a separate class.
 */
public interface Module {

  /** Functional hook for {@link #register(AppBuilder)}. */
  @FunctionalInterface
  interface RegisterHook {
    /**
     * Runs during {@link Module#register(AppBuilder)}.
     *
     * @param app the application builder
     * @throws Exception any failure
     */
    void run(AppBuilder app) throws Exception;
  }

  /** Functional hook for {@link #boot}, {@link #started}, {@link #serve}, {@link #stopServing}, or {@link #shutdown}. */
  @FunctionalInterface
  interface LifecycleHook {
    /**
     * Runs during a lifecycle phase.
     *
     * @param app the application
     * @throws Exception any failure
     */
    void run(App app) throws Exception;
  }

  /**
   * Creates a module with only a {@link #register} hook.
   *
   * @param id unique module id
   * @param register registration hook
   * @return the module
   */
  static Module of(String id, RegisterHook register) {
    return builder(id).register(register).build();
  }

  /**
   * Creates a module with {@link #register} and {@link #boot} hooks.
   *
   * @param id unique module id
   * @param register registration hook
   * @param boot boot hook
   * @return the module
   */
  static Module of(String id, RegisterHook register, LifecycleHook boot) {
    return builder(id).register(register).boot(boot).build();
  }

  /**
   * Creates a module with only a {@link #boot} hook.
   *
   * @param id unique module id
   * @param boot boot hook
   * @return the module
   */
  static Module onBoot(String id, LifecycleHook boot) {
    return builder(id).boot(boot).build();
  }

  /**
   * Starts building a lightweight functional module.
   *
   * @param id unique module id
   * @return the builder
   */
  static Builder builder(String id) {
    return new Builder(id);
  }

  /** Builder for lightweight inline modules. */
  final class Builder {
    private final String id;
    private @Nullable RegisterHook register;
    private @Nullable LifecycleHook boot;
    private @Nullable LifecycleHook started;
    private @Nullable LifecycleHook serve;
    private @Nullable LifecycleHook stopServing;
    private @Nullable LifecycleHook shutdown;

    private Builder(String id) {
      this.id = Objects.requireNonNull(id, "id");
    }

    /**
     * Sets the {@link Module#register} hook.
     *
     * @param hook the hook
     * @return this builder
     */
    public Builder register(RegisterHook hook) {
      this.register = Objects.requireNonNull(hook, "register");
      return this;
    }

    /**
     * Sets the {@link Module#boot} hook.
     *
     * @param hook the hook
     * @return this builder
     */
    public Builder boot(LifecycleHook hook) {
      this.boot = Objects.requireNonNull(hook, "boot");
      return this;
    }

    /**
     * Sets the {@link Module#started} hook.
     *
     * @param hook the hook
     * @return this builder
     */
    public Builder started(LifecycleHook hook) {
      this.started = Objects.requireNonNull(hook, "started");
      return this;
    }

    /**
     * Sets the {@link Module#serve} hook.
     *
     * @param hook the hook
     * @return this builder
     */
    public Builder serve(LifecycleHook hook) {
      this.serve = Objects.requireNonNull(hook, "serve");
      return this;
    }

    /**
     * Sets the {@link Module#stopServing} hook.
     *
     * @param hook the hook
     * @return this builder
     */
    public Builder stopServing(LifecycleHook hook) {
      this.stopServing = Objects.requireNonNull(hook, "stopServing");
      return this;
    }

    /**
     * Sets the {@link Module#shutdown} hook.
     *
     * @param hook the hook
     * @return this builder
     */
    public Builder shutdown(LifecycleHook hook) {
      this.shutdown = Objects.requireNonNull(hook, "shutdown");
      return this;
    }

    /**
     * Builds the module.
     *
     * @return the module
     */
    public Module build() {
      String moduleId = id;
      RegisterHook reg = register;
      LifecycleHook bt = boot;
      LifecycleHook st = started;
      LifecycleHook sv = serve;
      LifecycleHook ss = stopServing;
      LifecycleHook sd = shutdown;
      return new Module() {
        @Override
        public String id() {
          return moduleId;
        }

        @Override
        public void register(AppBuilder app) throws Exception {
          if (reg != null) {
            reg.run(app);
          }
        }

        @Override
        public void boot(App app) throws Exception {
          if (bt != null) {
            bt.run(app);
          }
        }

        @Override
        public void started(App app) throws Exception {
          if (st != null) {
            st.run(app);
          }
        }

        @Override
        public void serve(App app) throws Exception {
          if (sv != null) {
            sv.run(app);
          }
        }

        @Override
        public void stopServing(App app) throws Exception {
          if (ss != null) {
            ss.run(app);
          }
        }

        @Override
        public void shutdown(App app) throws Exception {
          if (sd != null) {
            sd.run(app);
          }
        }
      };
    }
  }

  /**
   * The module id.
   *
   * @return a unique id matching {@code [a-z][a-z0-9-]*}
   */
  String id();

  /**
   * Declares settings, provides services, registers drivers and contributes migrations. Must not
   * build services, read configuration values or start threads.
   *
   * @param app the builder, valid for the duration of this call
   * @throws Exception any failure; it is reported as a start-up problem naming this module
   */
  default void register(AppBuilder app) throws Exception {}

  /**
   * Reads configuration, looks up services, adds health checks and starts background work. Must
   * not provide new services.
   *
   * @param app the running application
   * @throws Exception any failure; it is reported as a start-up problem naming this module
   */
  default void boot(App app) throws Exception {}

  /**
   * Called after <em>every</em> module's {@link #boot} has completed, in module order. Use it for
   * work that needs the whole application assembled, such as compiling a route table that other
   * modules register into during {@code boot}, or starting to accept traffic. Must not provide new
   * services.
   *
   * <p>If any {@code boot} failed, no {@code started} hook runs. Modules whose {@code boot} ran are
   * shut down either way.
   *
   * @param app the running application
   * @throws Exception any failure; it is reported as a start-up problem naming this module
   */
  default void started(App app) throws Exception {}

  /**
   * Called after every module's {@link #started} has completed and background loops have started,
   * in module order. Use it to start accepting external traffic (such as an HTTP listener) so that
   * module registration order never lets traffic arrive while another module is still starting.
   *
   * @param app the running application
   * @throws Exception any failure; it is reported as a start-up problem naming this module
   */
  default void serve(App app) throws Exception {}

  /**
   * Called first during shutdown, right after background loops stop and before any module's
   * {@link #shutdown} hook runs, in reverse module order. Use it to stop accepting and drain
   * external traffic (such as an HTTP listener) while databases and pools are still open.
   *
   * @param app the application being shut down
   * @throws Exception any failure; it is logged and does not stop the shutdown
   */
  default void stopServing(App app) throws Exception {}

  /**
   * Stops background work started in {@link #boot} or {@link #started}. Called in reverse module order on shutdown.
   *
   * @param app the application being shut down
   * @throws Exception any failure; it is logged and does not stop the shutdown
   */
  default void shutdown(App app) throws Exception {}
}
