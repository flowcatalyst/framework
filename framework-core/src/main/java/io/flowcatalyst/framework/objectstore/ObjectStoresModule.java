package io.flowcatalyst.framework.objectstore;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.config.Secret;
import io.flowcatalyst.framework.config.Setting;
import io.flowcatalyst.framework.config.SettingStatus;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Background;
import io.flowcatalyst.framework.core.LoopOptions;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.core.MonotonicClock;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.metrics.Metrics;
import java.net.URI;
import java.net.URISyntaxException;
import java.time.Duration;
import java.time.Instant;
import java.time.InstantSource;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.regex.Pattern;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Provides {@link ObjectStores}: the object stores named in code, each with the driver its factory
 * names (config-and-code contract, section 3.4). Which stores exist is code; the module's settings
 * are those of the signed URLs of the {@code memory} and {@code folder} drivers ({@link
 * #SIGNED_URLS_KEY}, {@link #SIGNED_URLS_PUBLIC_BASE_URL}, {@link #SIGNED_URLS_PATH}) and of the
 * clean-up of abandoned multipart uploads ({@link #UPLOADS_MAX_AGE}, {@link
 * #UPLOADS_CLEANUP_INTERVAL}), object-stores contract section 13.5. The module claims the component,
 * so a misspelt {@code object-stores} key fails start-up.
 *
 * <p>The signed URLs of {@code memory} and {@code folder} stores are routes of the application,
 * served by {@code ObjectRoutesModule} in {@code framework-objectstore-routes}. Without a public
 * base URL those drivers answer {@link ObjectStoreUnsupportedException} to a URL request. Without
 * {@code object-stores.signed-urls.key} a process signs with a random key of its own, which is
 * allowed only when {@code APP_ENV} is {@code local} or {@code test} (owner ruling 2026-12-03).
 *
 * <p>The background loop {@value #CLEANUP_LOOP} aborts the multipart uploads started more than
 * {@code object-stores.uploads.max-age} ago in every store that cleans its uploads, every {@code
 * object-stores.uploads.cleanup-interval} spread by a tenth of it, first at start-up, without a
 * lock.
 *
 * <pre>{@code
 * ObjectStoresModule.builder()
 *     .store("archive", S3ObjectStores.s3("acme-archive"))                  // with framework-objectstore-s3
 *     .store("scratch", ObjectStoreFactories.folder(Path.of("/tmp/archive"))) // local and test only
 *     .defaultStore("archive")
 *     .build()
 * }</pre>
 */
public final class ObjectStoresModule implements Module {

  /** The module id. */
  public static final String ID = "object-stores";

  /** The default of {@link #SIGNED_URLS_PATH}. */
  public static final String DEFAULT_SIGNED_PATH = "/object-stores";

  /** The name of the loop that aborts abandoned multipart uploads. */
  public static final String CLEANUP_LOOP = "object-stores-upload-cleanup";

  /**
   * {@code object-stores.signed-urls.key}: the keys that sign the URLs of the memory and folder
   * stores, {@code <kid>:<base64url of 32 to 64 random bytes>}, comma-separated, the current key
   * first, then the previous one; at most two.
   */
  public static final Setting<Secret> SIGNED_URLS_KEY =
      Setting.secret("object-stores.signed-urls.key")
          .describedAs(
              "The keys that sign the URLs of the memory and folder stores: <kid>:<base64url of 32 to 64 random bytes>,"
                  + " comma-separated, the current key first, then the previous one. Without it each process signs with"
                  + " a random key of its own (allowed only when APP_ENV is local or test).");

  /** {@code object-stores.signed-urls.public-base-url}: where clients reach the application. */
  public static final Setting<String> SIGNED_URLS_PUBLIC_BASE_URL =
      Setting.string("object-stores.signed-urls.public-base-url")
          .describedAs(
              "Where clients reach the application (an absolute URL), for the signed URLs of the memory and folder"
                  + " stores; defaults to auth.public-base-url.");

  /** {@code object-stores.signed-urls.path}: the base path of the signed routes. */
  public static final Setting<String> SIGNED_URLS_PATH =
      Setting.string("object-stores.signed-urls.path")
          .withDefault(DEFAULT_SIGNED_PATH)
          .describedAs("The base path of the signed routes of the memory and folder stores.");

  /** {@code object-stores.uploads.max-age}: an unfinished multipart upload older than this is aborted. */
  public static final Setting<Duration> UPLOADS_MAX_AGE =
      Setting.duration("object-stores.uploads.max-age")
          .withDefault(Duration.ofHours(24))
          .checked(Setting.between(Duration.ofHours(1), Duration.ofHours(168)))
          .describedAs("An unfinished multipart upload older than this is aborted (1h to 168h).");

  /** {@code object-stores.uploads.cleanup-interval}: how often abandoned uploads are looked for. */
  public static final Setting<Duration> UPLOADS_CLEANUP_INTERVAL =
      Setting.duration("object-stores.uploads.cleanup-interval")
          .withDefault(Duration.ofHours(1))
          .checked(Setting.between(Duration.ofMinutes(1), Duration.ofHours(24)))
          .describedAs("How often abandoned multipart uploads are looked for (1m to 24h).");

  private static final Logger LOG = LoggerFactory.getLogger(ObjectStoresModule.class);
  private static final Pattern NAME = Pattern.compile("[a-z][a-z0-9-]*");
  private static final Pattern SIGNED_PATH = Pattern.compile("(/[A-Za-z0-9][A-Za-z0-9._-]*)+");

  private final Map<String, ObjectStoreFactory> stores;
  private final @Nullable String defaultStore;

  private ObjectStoresModule(Map<String, ObjectStoreFactory> stores, @Nullable String defaultStore) {
    this.stores = stores;
    this.defaultStore = defaultStore;
  }

  /**
   * Starts a module definition with no store.
   *
   * @return the builder
   */
  public static Builder builder() {
    return new Builder();
  }

  /** Builds an {@link ObjectStoresModule}. */
  public static final class Builder {
    private final Map<String, ObjectStoreFactory> stores = new LinkedHashMap<>();
    private @Nullable String defaultStore;

    private Builder() {}

    /**
     * Adds a named store.
     *
     * @param name {@code [a-z][a-z0-9-]*}, unique
     * @param factory builds it at start-up, with its driver
     * @return this builder
     * @throws IllegalArgumentException for an invalid or repeated name
     */
    public Builder store(String name, ObjectStoreFactory factory) {
      if (!NAME.matcher(name).matches()) {
        throw new IllegalArgumentException("object store name must match [a-z][a-z0-9-]*, was '" + name + "'");
      }
      if (stores.putIfAbsent(name, factory) != null) {
        throw new IllegalArgumentException("object store '" + name + "' is already given");
      }
      return this;
    }

    /**
     * Names the store {@link ObjectStores#defaultInstance()} returns. Needed with several stores;
     * with one, that one is the default.
     *
     * @param name a store added with {@link #store}
     * @return this builder
     */
    public Builder defaultStore(String name) {
      this.defaultStore = name;
      return this;
    }

    /**
     * Builds the module.
     *
     * @return the module
     * @throws IllegalArgumentException when the default names no store, or several stores have no
     *     default
     */
    public ObjectStoresModule build() {
      String chosen = defaultStore;
      if (chosen != null && !stores.containsKey(chosen)) {
        throw new IllegalArgumentException(
            "defaultStore '" + chosen + "' is not a store; stores: " + names(stores));
      }
      if (chosen == null && stores.size() == 1) {
        chosen = stores.keySet().iterator().next();
      }
      if (chosen == null && stores.size() > 1) {
        throw new IllegalArgumentException(
            "several object stores (" + names(stores) + "): name the default with defaultStore");
      }
      return new ObjectStoresModule(new LinkedHashMap<>(stores), chosen);
    }

    private static String names(Map<String, ?> stores) {
      return stores.isEmpty() ? "(none)" : String.join(", ", stores.keySet());
    }
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    app.claimComponent("object-stores");
    app.declare(SIGNED_URLS_KEY);
    app.declare(SIGNED_URLS_PUBLIC_BASE_URL);
    app.declare(SIGNED_URLS_PATH);
    app.declare(UPLOADS_MAX_AGE);
    app.declare(UPLOADS_CLEANUP_INTERVAL);
    app.provide(
        ObjectStores.class,
        lookup -> {
          Map<String, ObjectStore> built = new LinkedHashMap<>();
          List<Problem> problems = new ArrayList<>();
          for (Map.Entry<String, ObjectStoreFactory> e : stores.entrySet()) {
            try {
              ObjectStore store = e.getValue().create(e.getKey(), lookup);
              if (store == null) {
                throw new IllegalStateException("the factory returned null");
              }
              built.put(e.getKey(), store);
            } catch (StartupException se) {
              problems.addAll(se.problems());
            } catch (Exception ex) {
              problems.add(
                  new Problem(ID, "object store '" + e.getKey() + "'", null, "failed: " + describe(ex), ex));
            }
          }
          UrlSigner signer = null;
          String path = DEFAULT_SIGNED_PATH;
          if (problems.isEmpty()) {
            Config config = lookup.get(Config.class);
            path = config.get(SIGNED_URLS_PATH);
            try {
              signer = signer(built, config, lookup.get(InstantSource.class), path);
            } catch (IllegalArgumentException | IllegalStateException e) {
              problems.add(Problem.of(ID, "object-stores.signed-urls", String.valueOf(e.getMessage())));
            }
          }
          if (!problems.isEmpty()) {
            for (ObjectStore s : built.values()) {
              if (s instanceof AutoCloseable c) {
                try {
                  c.close();
                } catch (Exception ignored) {
                  // start-up is failing anyway; the problems list is what matters
                }
              }
            }
            throw new StartupException(problems);
          }
          MonotonicClock clock = lookup.get(MonotonicClock.class);
          Metrics metrics = lookup.get(Metrics.class);
          Map<String, ObjectStore> traced = new LinkedHashMap<>();
          for (Map.Entry<String, ObjectStore> e : built.entrySet()) {
            traced.put(e.getKey(), TracedObjectStore.wrap(e.getValue(), clock, metrics));
          }
          return new ObjectStores(traced, defaultStore, signer, path);
        });
  }

  /**
   * Makes the application's URL signer from the settings and gives it to every store whose signed
   * URLs are application routes. With no such store it makes none, so an application whose stores
   * are all {@code s3} needs none of the settings.
   */
  private static @Nullable UrlSigner signer(Map<String, ObjectStore> built, Config config, InstantSource clock, String path) {
    List<RouteSigned> routed = new ArrayList<>();
    for (ObjectStore s : built.values()) {
      if (s instanceof RouteSigned r) {
        routed.add(r);
      }
    }
    if (routed.isEmpty()) {
      return null;
    }
    String environment = config.environment();
    boolean local = environment.equals("local") || environment.equals("test");
    List<UrlSigner.SigningKey> keys = new ArrayList<>();
    String keyText = config.find(SIGNED_URLS_KEY).map(Secret::reveal).orElse("");
    if (!keyText.isBlank()) {
      try {
        keys.addAll(UrlSigner.parseKeys(keyText));
      } catch (IllegalArgumentException e) {
        throw new IllegalArgumentException(SIGNED_URLS_KEY.key() + ": " + e.getMessage(), e);
      }
    }
    String base = config.find(SIGNED_URLS_PUBLIC_BASE_URL).map(String::strip).orElse("");
    if (base.isEmpty()) {
      base = authPublicBaseUrl(config);
    }
    if (!SIGNED_PATH.matcher(path).matches()) {
      throw new IllegalArgumentException(
          SIGNED_URLS_PATH.key() + ": starts with / and does not end with one, of literal segments: '" + path + "'");
    }
    String routes = "";
    if (!base.isEmpty()) {
      String problem = checkBaseUrl(base, local);
      if (problem != null) {
        throw new IllegalArgumentException(SIGNED_URLS_PUBLIC_BASE_URL.key() + ": " + problem);
      }
      routes = (base.endsWith("/") ? base.substring(0, base.length() - 1) : base) + path;
    }
    if (keys.isEmpty()) {
      // Owner ruling 2026-12-03 (contract section 13.5): a random key is for one developer's
      // machine. Anywhere else a process that signs must be given the key its fellows have.
      if (!routes.isEmpty() && !local) {
        throw new IllegalArgumentException(
            SIGNED_URLS_KEY.key()
                + ": required when APP_ENV is not local or test (it is '"
                + environment
                + "') and a store signs URLs of the application's routes: a process without it would sign with a key"
                + " no other process has");
      }
      keys.add(UrlSigner.randomKey());
      LOG.info(
          "object-stores.signed-urls.key is not set: this process signs the URLs of its memory and folder stores with a"
              + " random key of its own, which no other process can verify");
    }
    UrlSigner signer = new UrlSigner(keys, routes, clock);
    for (RouteSigned r : routed) {
      r.bindSigner(signer);
    }
    return signer;
  }

  /** {@code auth.public-base-url} when the auth module declared it and it has a value, else "". */
  private static String authPublicBaseUrl(Config config) {
    for (SettingStatus s : config.statuses()) {
      String value = s.value();
      if (s.key().equals("auth.public-base-url") && value != null) {
        return value.strip();
      }
    }
    return "";
  }

  /** What is wrong with a public base URL, null when nothing is. */
  private static @Nullable String checkBaseUrl(String raw, boolean local) {
    URI u;
    try {
      u = new URI(raw);
    } catch (URISyntaxException e) {
      return "must be an absolute URL without user, query or fragment";
    }
    if (u.getScheme() == null
        || u.getHost() == null
        || u.getHost().isEmpty()
        || u.getRawUserInfo() != null
        || u.getRawQuery() != null
        || u.getRawFragment() != null) {
      return "must be an absolute URL without user, query or fragment";
    }
    String scheme = u.getScheme();
    if (scheme.equals("https") || (scheme.equals("http") && local)) {
      return null;
    }
    if (scheme.equals("http")) {
      return "must be https (http is allowed only when APP_ENV is local or test)";
    }
    return "must be an https URL";
  }

  @Override
  public void boot(App app) {
    ObjectStores stores = app.get(ObjectStores.class);
    Map<String, Multiparter> cleaned = new LinkedHashMap<>();
    for (String name : stores.names()) {
      if (stores.get(name) instanceof Multiparter m && m.cleansUploads()) {
        cleaned.put(name, m);
      }
    }
    if (cleaned.isEmpty()) {
      return;
    }
    Duration maxAge = app.config().get(UPLOADS_MAX_AGE);
    Duration interval = app.config().get(UPLOADS_CLEANUP_INTERVAL);
    InstantSource clock = app.get(InstantSource.class);
    app.get(Background.class)
        .loop(
            CLEANUP_LOOP,
            LoopOptions.every(interval).jitter(interval.dividedBy(10)),
            tick -> cleanUploads(cleaned, clock.instant().minus(maxAge)));
  }

  /** One run of the clean-up loop (contract section 16.3): a store that fails does not stop the rest. */
  private static void cleanUploads(Map<String, Multiparter> cleaned, Instant before) {
    List<String> failed = new ArrayList<>();
    for (Map.Entry<String, Multiparter> e : cleaned.entrySet()) {
      try {
        int n = e.getValue().abortUploadsBefore(before);
        if (n > 0) {
          LOG.info("aborted abandoned multipart uploads: store={} uploads={}", e.getKey(), n);
        }
      } catch (RuntimeException ex) {
        LOG.warn("abandoned multipart uploads could not be cleaned: store={} error={}", e.getKey(), ex.getMessage());
        failed.add("object store '" + e.getKey() + "': " + ex.getMessage());
      }
    }
    if (!failed.isEmpty()) {
      throw new ObjectStoreException(String.join("; ", failed));
    }
  }

  private static String describe(Throwable t) {
    StringBuilder sb = new StringBuilder();
    Throwable cur = t;
    for (int depth = 0; cur != null && depth < 4; depth++) {
      if (depth > 0) {
        sb.append(" <- ");
      }
      String m = cur.getMessage();
      String first = m == null ? "" : m.lines().findFirst().orElse("");
      sb.append(cur.getClass().getSimpleName());
      if (!first.isEmpty()) {
        sb.append(": ").append(first);
      }
      cur = cur.getCause() == cur ? null : cur.getCause();
    }
    return sb.toString();
  }
}
