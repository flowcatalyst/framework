package io.flowcatalyst.framework.secrets;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatIllegalArgumentException;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

import io.flowcatalyst.framework.config.Secret;
import io.flowcatalyst.framework.context.ClientId;
import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.LogCapture;
import io.flowcatalyst.framework.core.StartupException;
import java.nio.file.Path;
import java.time.Duration;
import java.util.Map;
import java.util.concurrent.atomic.AtomicLong;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

/** Writing a secret (secrets contract section 4, "Writing a secret"): the optional capability of a store. */
class SecretWriteTest {

  static final String VALUE = "s3cr3t-Value-42";
  static final SecretRef KEY = SecretRef.of("data-key");

  @TempDir Path dir;

  final ClientId acme = new ClientId("acme");
  final ClientId globex = new ClientId("globex");

  private App start(SecretsModule module, Map<String, String> env) {
    return App.builder().configDirectory(dir).environment(env).module(module).start();
  }

  private App start(SecretsModule module) {
    return start(module, Map.of("APP_ENV", "test"));
  }

  @Test
  void aMemoryStoreIsWrittenThroughTheResolver() {
    MemorySecretStore store = new MemorySecretStore();
    try (LogCapture logs = LogCapture.start();
        App app = start(SecretsModule.builder().store("keys", SecretStores.memory(store)).build())) {
      SecretResolver r = app.get(SecretResolver.class);
      assertThat(r.writable(KEY)).isTrue();
      assertThat(r.resolve(acme, KEY)).isInstanceOf(SecretResult.NotFound.class);

      r.put(acme, KEY, Secret.of(VALUE));

      assertThat(r.require(acme, KEY).reveal()).isEqualTo(VALUE);
      // the client comes from the caller: another client has nothing
      assertThat(r.resolve(globex, KEY)).isInstanceOf(SecretResult.NotFound.class);
      assertThat(store.lookup(acme, "data-key")).map(Secret::reveal).contains(VALUE);
      assertThat(logs.text()).doesNotContain(VALUE);
    }
  }

  @Test
  void putRefusesWhatCannotBeStored() {
    MemorySecretStore store = new MemorySecretStore();
    try (App app =
        start(
            SecretsModule.builder()
                .store("keys", SecretStores.memory(store))
                .store("env", SecretStores.env("CLIENT_SECRET_"))
                .defaultStore("keys")
                .build(),
            Map.of("APP_ENV", "test", "CLIENT_SECRET_ACME__DATA_KEY", VALUE))) {
      SecretResolver r = app.get(SecretResolver.class);
      // the env store cannot be written to, through its cache or not
      SecretRef env = SecretRef.parse("env:data-key");
      assertThat(r.writable(env)).isFalse();
      assertThatThrownBy(() -> r.put(acme, env, Secret.of("other")))
          .isInstanceOf(SecretReadOnlyException.class)
          .hasMessageContaining("'env'");
      assertThat(r.require(acme, env).reveal()).isEqualTo(VALUE);

      assertThatIllegalArgumentException().isThrownBy(() -> r.put(acme, KEY, Secret.of("")));
      SecretRef nowhere = SecretRef.parse("nowhere:data-key");
      assertThatIllegalArgumentException().isThrownBy(() -> r.put(acme, nowhere, Secret.of(VALUE)));
      assertThatIllegalArgumentException().isThrownBy(() -> r.writable(nowhere));
      assertThat(store.lookup(acme, "data-key")).isEmpty();
    }
  }

  @Test
  void putDropsTheCachedValueOfThisProcessOnly() {
    MemorySecretStore store = new MemorySecretStore();
    AtomicLong nanos = new AtomicLong();
    SecretStores.MemoryStore cached = SecretStores.memory(store).withCache(CachePolicy.defaults());
    try (App here = App.builder().configDirectory(dir).environment(Map.of("APP_ENV", "test")).monotonicClock(nanos::get)
            .module(SecretsModule.builder().store("keys", cached).build()).start();
        App there = App.builder().configDirectory(dir).environment(Map.of("APP_ENV", "test")).monotonicClock(nanos::get)
            .module(SecretsModule.builder().store("keys", cached).build()).start()) {
      SecretResolver h = here.get(SecretResolver.class);
      SecretResolver t = there.get(SecretResolver.class);
      store.set(acme, "data-key", "first");
      assertThat(h.require(acme, KEY).reveal()).isEqualTo("first");
      assertThat(t.require(acme, KEY).reveal()).isEqualTo("first");

      h.put(acme, KEY, Secret.of("second"));

      assertThat(h.require(acme, KEY).reveal()).as("the writer still serves the old value").isEqualTo("second");
      // the other replica keeps its cached value until the cache lets go of it
      assertThat(t.require(acme, KEY).reveal()).isEqualTo("first");
      nanos.addAndGet(Duration.ofMinutes(5).plusSeconds(1).toNanos());
      assertThat(t.require(acme, KEY).reveal()).isEqualTo("second");
    }
  }

  @Test
  void theMemoryStoreIsForLocalAndTestOnly() {
    SecretsModule module = SecretsModule.builder().store("keys", SecretStores.memory(new MemorySecretStore())).build();
    assertThatThrownBy(() -> start(module, Map.of("APP_ENV", "production")))
        .isInstanceOf(StartupException.class)
        .hasMessageContaining("for tests and local development");
    try (App app = start(module, Map.of("APP_ENV", "local"))) {
      assertThat(app.get(SecretResolver.class).writable(KEY)).isTrue();
    }
    // delete, and a store used directly
    MemorySecretStore store = new MemorySecretStore();
    store.set(acme, "data-key", VALUE);
    store.delete(acme, "data-key");
    assertThat(store.find(acme, "data-key")).isInstanceOf(SecretResult.NotFound.class);
    assertThatIllegalArgumentException().isThrownBy(() -> store.put(acme, "Not A Name", Secret.of(VALUE)));
    assertThat(store.toString()).isEqualTo("MemorySecretStore");
  }
}
