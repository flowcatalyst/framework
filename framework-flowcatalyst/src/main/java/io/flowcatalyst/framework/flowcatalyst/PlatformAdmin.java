package io.flowcatalyst.framework.flowcatalyst;

import io.flowcatalyst.framework.context.ApplicationCode;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.secrets.SecretResolver;
import org.jspecify.annotations.Nullable;

/**
 * Linear Declare &rarr; Build entry points for the four platform-projected admin sections (event
 * types &amp; roles, users, activity, and platform config).
 */
public final class PlatformAdmin {

  private PlatformAdmin() {}

  /** Declares the {@code event-types} and {@code roles} admin sections. */
  public static EventTypesAndRoles declareEventTypesAndRoles(
      FwApp app, ApplicationCode application) {
    PlatformAdminModule mod = PlatformAdminModule.of(application);
    mod.declare(app.module(PlatformAdminModule.ID));
    return new EventTypesAndRoles(mod);
  }

  /** Declares the {@code users} admin section. */
  public static Users declareUsers(FwApp app, ApplicationCode application) {
    PlatformUsersAdminModule mod = PlatformUsersAdminModule.of(application);
    mod.declare(app.module(PlatformUsersAdminModule.ID));
    return new Users(mod);
  }

  /** Declares the {@code activity} admin section. */
  public static Activity declareActivity(FwApp app, ApplicationCode application) {
    PlatformActivityAdminModule mod = PlatformActivityAdminModule.of(application);
    mod.declare(app.module(PlatformActivityAdminModule.ID));
    return new Activity(mod);
  }

  /** Declares the {@code platform-config} admin section. */
  public static ConfigSection declareConfig(FwApp app, ApplicationCode application) {
    PlatformConfigAdminModule mod = PlatformConfigAdminModule.of(application);
    mod.declare(app.module(PlatformConfigAdminModule.ID));
    return new ConfigSection(mod);
  }

  public static final class EventTypesAndRoles {
    private final PlatformAdminModule mod;

    private EventTypesAndRoles(PlatformAdminModule mod) {
      this.mod = mod;
    }

    public void mount(Routes routes, PlatformClient client) {
      mod.mount(routes, client);
    }
  }

  public static final class Users {
    private final PlatformUsersAdminModule mod;

    private Users(PlatformUsersAdminModule mod) {
      this.mod = mod;
    }

    public void mount(Routes routes, PlatformClient client) {
      mod.mount(routes, client);
    }
  }

  public static final class Activity {
    private final PlatformActivityAdminModule mod;

    private Activity(PlatformActivityAdminModule mod) {
      this.mod = mod;
    }

    public void mount(Routes routes, PlatformClient client) {
      mod.mount(routes, client);
    }
  }

  public static final class ConfigSection {
    private final PlatformConfigAdminModule mod;

    private ConfigSection(PlatformConfigAdminModule mod) {
      this.mod = mod;
    }

    public void mount(Routes routes, PlatformClient client) {
      mod.mount(routes, client, null);
    }

    public void mount(Routes routes, PlatformClient client, @Nullable SecretResolver secrets) {
      mod.mount(routes, client, secrets);
    }
  }
}
