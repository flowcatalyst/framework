package io.flowcatalyst.framework.objectstore.routes;

import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.objectstore.ObjectStore;
import io.flowcatalyst.framework.objectstore.ObjectStoreCapabilityContract;
import io.flowcatalyst.framework.objectstore.ObjectStoreFactories;
import io.flowcatalyst.framework.objectstore.ObjectStores;
import java.nio.file.Path;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.io.TempDir;

/** The folder driver's whole suite, its signed URLs served by the routes over a real server. */
class FolderRoutesContractTest extends ObjectStoreCapabilityContract {

  @TempDir static Path config;
  @TempDir static Path folder;

  private static App app;
  private static ObjectStore store;

  @BeforeAll
  static void start() {
    app =
        RoutedStores.start(
            config,
            "files",
            ObjectStoreFactories.folder(folder).withMaxBytes(4096).withMaxStreamBytes(REQUIRED_STREAM_LIMIT),
            RoutedStores.env());
    store = app.get(ObjectStores.class).get("files");
  }

  @AfterAll
  static void stop() {
    app.close();
  }

  @Override
  protected ObjectStore store() {
    return store;
  }

  @Override
  protected int limit() {
    return 4096;
  }

  @Override
  protected String target(String url) {
    return RoutedStores.local(app, url);
  }
}
