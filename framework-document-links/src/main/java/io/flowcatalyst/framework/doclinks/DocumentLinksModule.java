package io.flowcatalyst.framework.doclinks;

import io.flowcatalyst.framework.config.Config;
import io.flowcatalyst.framework.config.Setting;
import io.flowcatalyst.framework.config.SettingStatus;
import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Ids;
import io.flowcatalyst.framework.core.Lookup;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.database.Databases;
import io.flowcatalyst.framework.database.MigrationSet;
import io.flowcatalyst.framework.http.Method;
import io.flowcatalyst.framework.http.Request;
import io.flowcatalyst.framework.http.Response;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.objectstore.ObjectStoreCapabilities;
import io.flowcatalyst.framework.objectstore.ObjectStoreUnsupportedException;
import io.flowcatalyst.framework.objectstore.ObjectStores;
import io.flowcatalyst.framework.objectstore.ReadUrlOptions;
import io.flowcatalyst.framework.partitions.Interval;
import io.flowcatalyst.framework.partitions.Key;
import io.flowcatalyst.framework.partitions.Partitions;
import io.flowcatalyst.framework.partitions.Retention;
import io.flowcatalyst.framework.partitions.Table;
import io.flowcatalyst.framework.pipeline.Middleware;
import java.net.URI;
import java.net.URISyntaxException;
import java.time.InstantSource;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.function.Function;
import java.util.regex.Pattern;
import javax.sql.DataSource;
import org.jspecify.annotations.Nullable;

/**
 * The document-links module (document-links contract): the settings {@code
 * document-links.public-base-url} and {@code document-links.path}, the migration set that creates
 * {@code fw_document_links}, and the route {@code GET {path}/{id}}. It provides {@link
 * DocumentLinks}.
 *
 * <pre>{@code
 * Middleware<Request, Response> limit =
 *     RateLimit.by(RedisRateLimiter.create(...), KeyResolvers.clientAddress()).build();
 * App.builder()
 *     .module(new DatabaseModule())
 *     .module(PartitionsModule.builder().table(DocumentLinksModule.table()).build())
 *     .module(ObjectStoresModule.builder().store("invoices", ObjectStoreFactories.s3(...)).build())
 *     .module(DocumentLinksModule.builder()
 *         .limit(limit)
 *         .clientGate(lookup -> lookup.get(ClientRegistry.class)::onlyActive) // with the client lifecycle
 *         .build())
 *     ...
 * }</pre>
 *
 * <p>Start-up problems, reported together: no public base URL; one that is not {@code https}
 * outside {@code local} and {@code test}, or has a user, a query or a fragment; a path that is not
 * literal segments; no rate limit; the table not registered with the partition manager; no object
 * stores; no default database; a client prefix whose answer for a test client does not end with
 * {@code /}.
 */
public final class DocumentLinksModule implements Module {

  /** The module's id; it claims the configuration component {@code document-links}. */
  public static final String ID = "document-links";

  /**
   * {@code document-links.public-base-url}: where readers reach the application. Unset or blank, it
   * is {@code auth.public-base-url}.
   */
  public static final Setting<String> PUBLIC_BASE_URL =
      Setting.string("document-links.public-base-url")
          .describedAs(
              "Where readers reach the application: an absolute https URL without query or fragment (http only when APP_ENV is local or test). Defaults to auth.public-base-url.");

  /** {@code document-links.path}: the route's base path. */
  public static final Setting<String> PATH =
      Setting.string("document-links.path")
          .withDefault(DocumentLinks.DEFAULT_PATH)
          .describedAs("The base path of the document-link route: literal segments, starting with / and not ending with one.");

  private static final Pattern LITERAL_PATH = Pattern.compile("(/[A-Za-z0-9][A-Za-z0-9._-]*)+");

  /** The client the client prefix function is asked about at start-up. */
  private static final ClientId PREFIX_CHECK_CLIENT = new ClientId("client-prefix-check");

  private final @Nullable Middleware<Request, Response> limit;
  private final Function<ClientId, String> prefix;
  private final @Nullable Function<Lookup, ClientGate> gate;
  private final @Nullable Function<Locale, byte @Nullable []> page;

  private DocumentLinksModule(Builder b) {
    this.limit = b.limit;
    this.prefix = b.prefix;
    this.gate = b.gate;
    this.page = b.page;
  }

  /**
   * A builder.
   *
   * @return the builder
   */
  public static Builder builder() {
    return new Builder();
  }

  /**
   * {@code clients/{client}/}, the layout of the client-lifecycle exports and purge prefixes: the
   * default client prefix.
   *
   * @param client the client
   * @return the prefix
   */
  public static String defaultClientPrefix(ClientId client) {
    return "clients/" + client.value() + "/";
  }

  /**
   * The declaration of {@code fw_document_links} for the partition manager: partitioned on the id,
   * by week, four weeks created ahead, dropped after {@link DocumentLinks#RETENTION} (105 days). The
   * retention is the module's. Give it to {@code PartitionsModule.builder().table(...)}; start-up is
   * refused without it. Expired and used-up rows are not deleted one by one: the route refuses them
   * and the partition manager drops them by week.
   *
   * @return the table
   */
  public static Table table() {
    return Table.named(DocumentLinks.TABLE_NAME)
        .by(Key.byId(DocumentLinks.ID_PREFIX))
        .interval(Interval.WEEK)
        .ahead(4)
        .retention(Retention.dropAfter(DocumentLinks.RETENTION));
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    app.claimComponent(ID);
    app.declare(PUBLIC_BASE_URL);
    app.declare(PATH);
    MigrationSet.contribute(app, DocumentLinksModule.class, "db/migration/document-links");
    app.provide(DocumentLinks.class, this::build);
  }

  private DocumentLinks build(Lookup lookup) {
    Config config = lookup.get(Config.class);
    List<Problem> problems = new ArrayList<>();
    String env = config.environment();
    boolean local = env.equals("local") || env.equals("test");
    String base = publicBaseUrl(config);
    if (base.isEmpty()) {
      problems.add(
          Problem.of(
              ID,
              PUBLIC_BASE_URL.key(),
              "no public base URL: set document-links.public-base-url (or auth.public-base-url), where readers reach the application"));
    } else {
      String wrong = checkBaseUrl(base, local);
      if (wrong != null) {
        problems.add(Problem.of(ID, PUBLIC_BASE_URL.key(), wrong));
      }
    }
    String path = config.get(PATH);
    if (!LITERAL_PATH.matcher(path).matches()) {
      problems.add(
          Problem.of(ID, PATH.key(), "must be literal segments, starting with / and not ending with one, such as /document-links"));
    }
    if (limit == null) {
      problems.add(
          Problem.of(
              ID,
              null,
              "no rate limit: give DocumentLinksModule.builder().limit(...) (RateLimit.by(limiter, KeyResolvers.clientAddress()).build();"
                  + " the Redis limiter with more than one replica)"));
    }
    DataSource dataSource = null;
    try {
      dataSource = lookup.get(Databases.class).defaultInstance().dataSource();
    } catch (RuntimeException e) {
      problems.add(Problem.of(ID, null, "the module needs DatabaseModule with a default instance, where " + DocumentLinks.TABLE_NAME + " is"));
    }
    boolean registered;
    try {
      registered = lookup.get(Partitions.class).tables().contains(DocumentLinks.TABLE_NAME);
    } catch (RuntimeException e) {
      registered = false;
    }
    if (!registered) {
      problems.add(
          Problem.of(
              ID,
              DocumentLinks.TABLE_NAME,
              "the table "
                  + DocumentLinks.TABLE_NAME
                  + " is not registered with the partition manager: add PartitionsModule.builder().table(DocumentLinksModule.table())"
                  + " to the application's modules (framework-partitions)"));
    }
    ObjectStores stores = null;
    try {
      stores = lookup.get(ObjectStores.class);
    } catch (RuntimeException e) {
      problems.add(Problem.of(ID, null, "no object stores: the module needs ObjectStoresModule, whose stores the links name"));
    }
    String answer = prefix.apply(PREFIX_CHECK_CLIENT);
    if (!answer.endsWith("/") || answer.equals("/")) {
      problems.add(
          Problem.of(
              ID,
              null,
              "the client prefix function must answer a prefix that ends with / (\"clients/c1\" is also a prefix of \"clients/c10/...\");"
                  + " for a test client it answered \""
                  + answer
                  + "\""));
    }
    ClientGate clientGate = gate == null ? null : gate.apply(lookup);
    if (!problems.isEmpty() || dataSource == null || stores == null) {
      throw new StartupException(problems);
    }
    Metrics metrics = lookup.get(Metrics.class);
    return new DocumentLinks(
        dataSource,
        stores,
        signingStores(stores),
        lookup.get(InstantSource.class),
        lookup.get(Ids.class),
        new DocumentLinks.Settings(LinkText.base(base, path), path, prefix, clientGate, page),
        metrics.counter("fw_document_links_created_total", "Document links written."),
        metrics.counter("fw_document_links_revoked_total", "Document links revoked (rows)."),
        metrics.counter(
            "fw_document_links_requests_total",
            "Requests of the document-link route, by outcome (redirected, refused, failed) and, for a refusal, its reason.",
            "outcome",
            "reason"));
  }

  /**
   * The stores that can sign a read URL (contract section 19: {@code CANNOT_SIGN} is decided at
   * start-up). A driver without the capability, and a memory or folder store without the signed
   * routes, cannot. The probe signs a URL that is thrown away; another failure (an S3 store whose
   * credentials are not reachable at start-up) counts as able to sign, and the route then answers
   * {@code 503}.
   */
  private static Set<String> signingStores(ObjectStores stores) {
    Set<String> out = new HashSet<>();
    for (String name : stores.names()) {
      try {
        ObjectStoreCapabilities.readUrl(
            stores.get(name), "document-links/probe", ReadUrlOptions.defaults().withExpiry(DocumentLinks.REDIRECT_EXPIRY));
        out.add(name);
      } catch (ObjectStoreUnsupportedException e) {
        // cannot sign
      } catch (RuntimeException e) {
        out.add(name);
      }
    }
    return out;
  }

  /** {@code document-links.public-base-url}, or {@code auth.public-base-url} when it is unset or blank. */
  private static String publicBaseUrl(Config config) {
    String own = config.find(PUBLIC_BASE_URL).orElse("").strip();
    if (!own.isEmpty()) {
      return own;
    }
    for (SettingStatus s : config.statuses()) {
      String value = s.value();
      if (s.key().equals("auth.public-base-url") && value != null) {
        return value.strip();
      }
    }
    return "";
  }

  /** What is wrong with a public base URL; null when nothing is. */
  static @Nullable String checkBaseUrl(String raw, boolean local) {
    URI u;
    try {
      u = new URI(raw);
    } catch (URISyntaxException e) {
      return "must be an absolute URL without user, query or fragment";
    }
    if (u.getHost() == null || u.getRawUserInfo() != null || u.getRawQuery() != null || u.getRawFragment() != null || raw.contains("?")) {
      return "must be an absolute URL without user, query or fragment";
    }
    String scheme = u.getScheme();
    if ("https".equals(scheme) || ("http".equals(scheme) && local)) {
      return null;
    }
    if ("http".equals(scheme)) {
      return "must be https (http is allowed only when APP_ENV is local or test)";
    }
    return "must be an https URL";
  }

  @Override
  public void boot(App app) {
    DocumentLinks links = app.get(DocumentLinks.class);
    Middleware<Request, Response> l = limit;
    if (l == null) {
      throw new IllegalStateException("unreachable: start-up refuses a module without a rate limit");
    }
    LinkRoute route = new LinkRoute(links, l);
    Routes routes = app.get(Routes.class).forModule(ID);
    String pattern = links.settings().path() + "/{id}";
    for (Method m : Method.values()) {
      routes.add(m, pattern, m == Method.GET ? route::get : route::notAllowed);
    }
  }

  /** What the module works with: facts of code, not settings. */
  public static final class Builder {

    private @Nullable Middleware<Request, Response> limit;
    private Function<ClientId, String> prefix = DocumentLinksModule::defaultClientPrefix;
    private @Nullable Function<Lookup, ClientGate> gate;
    private @Nullable Function<Locale, byte @Nullable []> page;

    private Builder() {}

    /**
     * The route's rate limit: required. Keyed by the caller's address ({@code
     * RateLimit.by(limiter, KeyResolvers.clientAddress()).build()}); the Redis limiter with more
     * than one replica. It runs after the method check and before anything is read.
     *
     * @param value the rate-limit middleware
     * @return this
     */
    public Builder limit(Middleware<Request, Response> value) {
      this.limit = value;
      return this;
    }

    /**
     * Where a client's objects lie: a link's key must start with {@code prefix(client)} (contract
     * section 4.2). The answer must end with {@code /} ({@code clients/c1} is also a prefix of {@code
     * clients/c10/...}); start-up checks it for a test client. Default {@link #defaultClientPrefix}.
     *
     * @param value the prefix function
     * @return this
     */
    public Builder clientPrefix(Function<ClientId, String> value) {
      this.prefix = value;
      return this;
    }

    /**
     * The client gate (contract section 9): a link whose client is not {@code ACTIVE} gets the one
     * answer. With the client lifecycle: {@code .clientGate(lookup ->
     * lookup.get(ClientRegistry.class)::onlyActive)}. Without it links work until they expire or are
     * revoked.
     *
     * @param value what finds the gate when the module is built
     * @return this
     */
    public Builder clientGate(Function<Lookup, ClientGate> value) {
      this.gate = value;
      return this;
    }

    /**
     * The page of the one answer for the request's language (the first tag of {@code
     * Accept-Language}, {@link Locale#ROOT} when there is none). It never sees the link, so it cannot
     * vary by reason; it must answer the same bytes for the same language. Null or an empty answer
     * is the framework's page ({@link DocumentLinks#defaultRefusalPage()}).
     *
     * @param value the page by language
     * @return this
     */
    public Builder refusalPage(Function<Locale, byte @Nullable []> value) {
      this.page = value;
      return this;
    }

    /**
     * Builds the module.
     *
     * @return the module
     */
    public DocumentLinksModule build() {
      return new DocumentLinksModule(this);
    }
  }
}
