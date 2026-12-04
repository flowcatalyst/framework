package io.flowcatalyst.framework.objectstore;

import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.Set;
import org.jspecify.annotations.Nullable;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The object stores of an application, by name. Provided by {@link ObjectStoresModule}.
 *
 * <pre>{@code
 * ObjectStore archive = app.get(ObjectStores.class).get("archive");
 * archive.put("sets/2026-10-21/apply-1.json", bytes);
 * }</pre>
 */
public final class ObjectStores implements AutoCloseable {

  private static final Logger LOG = LoggerFactory.getLogger(ObjectStores.class);

  private final Map<String, ObjectStore> stores;
  private final @Nullable String defaultName;
  private final @Nullable UrlSigner signer;
  private final String signedPath;

  ObjectStores(Map<String, ObjectStore> stores, @Nullable String defaultName) {
    this(stores, defaultName, null, ObjectStoresModule.DEFAULT_SIGNED_PATH);
  }

  ObjectStores(Map<String, ObjectStore> stores, @Nullable String defaultName, @Nullable UrlSigner signer, String signedPath) {
    this.stores = Collections.unmodifiableMap(new LinkedHashMap<>(stores));
    this.defaultName = defaultName;
    this.signer = signer;
    this.signedPath = signedPath;
  }

  /**
   * A store by name.
   *
   * @param name the name given to {@link ObjectStoresModule.Builder#store}
   * @return the store
   * @throws IllegalArgumentException when there is no such store
   */
  public ObjectStore get(String name) {
    ObjectStore store = stores.get(name);
    if (store == null) {
      throw new IllegalArgumentException(
          "no ObjectStore named '"
              + name
              + "'; known stores: "
              + (stores.isEmpty() ? "(none)" : String.join(", ", stores.keySet())));
    }
    return store;
  }

  /**
   * The default store.
   *
   * @return the store
   * @throws IllegalStateException when none is configured
   */
  public ObjectStore defaultInstance() {
    String name = defaultName;
    if (name == null) {
      throw new IllegalStateException("no ObjectStore is configured");
    }
    return get(name);
  }

  /**
   * The names of every store.
   *
   * @return names, in the order they were added
   */
  public Set<String> names() {
    return stores.keySet();
  }

  /**
   * Checks a request to the signed routes of the {@code memory} and {@code folder} stores
   * (contract section 13.3). {@code framework-objectstore-routes} calls it; an application has no
   * need to.
   *
   * @param method the request's method ({@code HEAD} is verified as {@code GET})
   * @param store the {@code {store}} of its path
   * @param rawQuery its query string, as sent
   * @return what the URL allows, that it has expired, or that it is not a URL this application
   *     signed
   */
  public SignedUrlCheck verifySignedRequest(String method, String store, @Nullable String rawQuery) {
    UrlSigner s = signer;
    if (s == null) {
      return new SignedUrlCheck.Invalid("this application signs no URLs");
    }
    return s.verify(method, store, rawQuery, n -> stores.get(n) instanceof ObjectStore o && o instanceof RouteSigned ? o : null);
  }

  /**
   * The base path of the signed routes ({@code object-stores.signed-urls.path}).
   *
   * @return the path, for example {@code /object-stores}
   */
  public String signedPath() {
    return signedPath;
  }

  /**
   * The largest body a signed write may carry: the largest stream limit among the stores the signed
   * routes serve.
   *
   * @return the limit in bytes, 0 when the routes serve no store
   */
  public long maxSignedBody() {
    long most = 0;
    for (ObjectStore s : stores.values()) {
      if (s instanceof RouteSigned r) {
        most = Math.max(most, r.streamLimit());
      }
    }
    return most;
  }

  /** Closes every store that is {@link AutoCloseable}; a failure is logged and does not stop the rest. */
  @Override
  public void close() {
    for (Map.Entry<String, ObjectStore> e : stores.entrySet()) {
      if (e.getValue() instanceof AutoCloseable closeable) {
        try {
          closeable.close();
        } catch (Exception ex) {
          LOG.warn("closing object store '{}' failed", e.getKey(), ex);
        }
      }
    }
  }
}
