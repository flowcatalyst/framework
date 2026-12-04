package io.flowcatalyst.framework.protect;

import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Lookup;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.core.Problem;
import io.flowcatalyst.framework.core.StartupException;
import io.flowcatalyst.framework.locks.LockStore;
import io.flowcatalyst.framework.locks.Locks;
import io.flowcatalyst.framework.metrics.Counter;
import io.flowcatalyst.framework.metrics.Metrics;
import io.flowcatalyst.framework.secrets.SecretRef;
import io.flowcatalyst.framework.secrets.SecretResolver;
import java.time.InstantSource;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.jspecify.annotations.Nullable;

/**
 * The data-protection module (id {@code protect}; data-protection contract section 10): provides
 * {@link Protector} over the protected fields named in code and the per-client secret that holds a
 * client's key ring. It has no configuration and no table; the module claims the component, so a
 * leftover {@code protect} key fails start-up. It needs {@code SecretsModule} and, when the key's
 * secret store can be written to, {@code LocksModule}.
 *
 * <pre>{@code
 * ProtectModule.builder()
 *     .field(Customers.IDENTITY_NUMBER)
 *     .field(Customers.EMAIL)
 *     .locks()   // the default lock store; one every replica shares (database or redis)
 *     .build()
 * }</pre>
 *
 * <p>Every start-up problem is reported at once: a malformed label, two fields with one label, no
 * secrets module (none given, or one without the store the key's reference names), and a secret
 * store that can be written to without a lock.
 */
public final class ProtectModule implements Module {

  /** The module id. */
  public static final String ID = "protect";

  /** The name of the per-client secret that holds a client's key ring, in the default secret store. */
  public static final String DEFAULT_KEY_NAME = "data-key";

  /** The longest name a lock key may have (locks contract section 1). */
  private static final int MAX_LOCK_NAME = 200;

  private final List<ProtectedField> fields;
  private final SecretRef keyRef;
  private final boolean useLocks;
  private final @Nullable String lockStore;

  private ProtectModule(List<ProtectedField> fields, SecretRef keyRef, boolean useLocks, @Nullable String lockStore) {
    this.fields = fields;
    this.keyRef = keyRef;
    this.useLocks = useLocks;
    this.lockStore = lockStore;
  }

  /**
   * Starts a module definition with no field.
   *
   * @return the builder
   */
  public static Builder builder() {
    return new Builder();
  }

  /** Builds a {@link ProtectModule}. */
  public static final class Builder {
    private final List<ProtectedField> fields = new ArrayList<>();
    private SecretRef keyRef = SecretRef.of(DEFAULT_KEY_NAME);
    private boolean useLocks;
    private @Nullable String lockStore;

    private Builder() {}

    /**
     * Declares a protected field. A field that is not given here cannot be sealed or opened. Its
     * label is checked at start-up.
     *
     * @param field the field, a constant of the application
     * @return this builder
     */
    public Builder field(ProtectedField field) {
      fields.add(field);
      return this;
    }

    /**
     * Declares several protected fields.
     *
     * @param values the fields
     * @return this builder
     */
    public Builder fields(ProtectedField... values) {
      fields.addAll(List.of(values));
      return this;
    }

    /**
     * Names the per-client secret that holds a client's key ring (default the name {@value
     * #DEFAULT_KEY_NAME} in the default secret store). It is as fixed as a field's label: point it
     * elsewhere and every client reads as having no key.
     *
     * @param value the reference
     * @return this builder
     */
    public Builder keyRef(SecretRef value) {
      this.keyRef = value;
      return this;
    }

    /**
     * Creates and destroys a client's key under a lock of the default lock store. Required when the
     * secret store of the key can be written to (the platform driver): two replicas making a client's
     * first protected write at once must end with one key, and until the platform offers "create only
     * if absent" a fleet-wide lock for the client is what guarantees it (contract section 7). Use a
     * lock store every replica shares (database or redis), not the memory store, outside tests.
     *
     * @return this builder
     */
    public Builder locks() {
      this.useLocks = true;
      this.lockStore = null;
      return this;
    }

    /**
     * As {@link #locks()}, with a named lock store.
     *
     * @param store a store of {@code LocksModule}
     * @return this builder
     */
    public Builder locks(String store) {
      this.useLocks = true;
      this.lockStore = store;
      return this;
    }

    /**
     * Builds the module.
     *
     * @return the module
     */
    public ProtectModule build() {
      return new ProtectModule(List.copyOf(fields), keyRef, useLocks, lockStore);
    }
  }

  /**
   * The labels of the declared fields, in the order given.
   *
   * @return the labels
   */
  public List<String> fields() {
    return fields.stream().map(ProtectedField::label).toList();
  }

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    app.claimComponent(ID);
    app.provide(Protector.class, this::create);
  }

  private Protector create(Lookup lookup) {
    List<Problem> problems = new ArrayList<>();
    Map<String, ProtectedField> declared = new LinkedHashMap<>();
    for (ProtectedField f : fields) {
      String problem = f.problem();
      if (problem == null && declared.containsKey(f.label())) {
        problem = "two protected fields have the label '" + f.label() + "'";
      }
      if (problem != null) {
        problems.add(Problem.of(ID, "field " + f.label(), problem));
        continue;
      }
      declared.put(f.label(), f);
    }

    String secretKey = "secret " + keyRef;
    @Nullable SecretResolver resolver = null;
    boolean writable = false;
    if (Protector.lockName(keyRef).length() > MAX_LOCK_NAME) {
      problems.add(
          Problem.of(ID, secretKey, "the store and the name of the key's secret are too long together to name the key's lock"));
    } else {
      try {
        resolver = lookup.get(SecretResolver.class);
      } catch (RuntimeException e) {
        // the graph recorded that no module provides it; say what it is for
        problems.add(
            Problem.of(
                ID,
                secretKey,
                "no secrets module: ProtectModule needs the SecretResolver (SecretsModule) that holds the clients' keys"));
      }
      if (resolver != null) {
        try {
          writable = resolver.writable(keyRef);
        } catch (RuntimeException e) {
          problems.add(Problem.of(ID, secretKey, "no secrets module for the clients' keys: " + e.getMessage()));
          resolver = null;
        }
      }
    }

    @Nullable LockStore lock = null;
    if (useLocks) {
      try {
        Locks locks = lookup.get(Locks.class);
        lock = lockStore == null ? locks.defaultInstance() : locks.get(lockStore);
      } catch (RuntimeException e) {
        problems.add(
            Problem.of(ID, "locks", "ProtectModule.builder().locks() was given but no such lock store is available (LocksModule)"
                + (e.getMessage() == null ? "" : ": " + e.getMessage())));
      }
    } else if (writable) {
      problems.add(
          Problem.of(
              ID,
              secretKey,
              "the secret store of the clients' keys can be written to, so a client's key is created on its first protected"
                  + " write, and that needs a lock every replica shares: ProtectModule.builder().locks()"));
    }

    Counter ops =
        lookup
            .get(Metrics.class)
            .counter(
                "fw_protect_operations_total",
                "Seals, opens and index values of protected fields, by operation and outcome.",
                "op",
                "outcome");
    InstantSource clock = lookup.get(InstantSource.class);
    if (!problems.isEmpty() || resolver == null) {
      throw new StartupException(problems);
    }
    return new Protector(resolver, keyRef, lock, writable, clock, declared, ops);
  }

  @Override
  public String toString() {
    return "ProtectModule" + fields();
  }
}
