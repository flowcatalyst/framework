package io.flowcatalyst.framework.objectstore.routes;

import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.http.jetty.HttpServer;
import io.flowcatalyst.framework.http.jetty.JettyHttpModule;
import io.flowcatalyst.framework.objectstore.ObjectStoreFactory;
import io.flowcatalyst.framework.objectstore.ObjectStoresModule;
import java.nio.file.Path;
import java.time.InstantSource;
import java.util.HashMap;
import java.util.Map;

/** Starts an application with one store, the signed routes and a real server on port 0. */
final class RoutedStores {

  /** The public base URL the tests sign with; requests go to the real server instead. */
  static final String PUBLIC = "http://objects.example.test";

  private RoutedStores() {}

  static Map<String, String> env(String... kv) {
    Map<String, String> env = new HashMap<>();
    env.put("HTTP_PORT", "0");
    env.put("HTTP_HOST", "127.0.0.1");
    env.put("APP_ENV", "test");
    env.put("OBJECT_STORES_SIGNED_URLS_PUBLIC_BASE_URL", PUBLIC);
    for (int i = 0; i < kv.length; i += 2) {
      if (kv[i + 1] == null) {
        env.remove(kv[i]);
      } else {
        env.put(kv[i], kv[i + 1]);
      }
    }
    return env;
  }

  static App start(Path config, String store, ObjectStoreFactory factory, Map<String, String> env) {
    return start(config, store, factory, env, InstantSource.system());
  }

  static App start(Path config, String store, ObjectStoreFactory factory, Map<String, String> env, InstantSource clock) {
    return App.builder()
        .configDirectory(config)
        .environment(env)
        .instantSource(clock)
        .module(ObjectStoresModule.builder().store(store, factory).build())
        .module(new ObjectRoutesModule())
        .module(new JettyHttpModule())
        .start();
  }

  /** The same with one more module, registered before the routes. */
  static App start(Path config, String store, ObjectStoreFactory factory, Map<String, String> env, Module more) {
    AppBuilder b = App.builder().configDirectory(config).environment(env).module(ObjectStoresModule.builder().store(store, factory).build());
    return b.module(more).module(new ObjectRoutesModule()).module(new JettyHttpModule()).start();
  }

  /** The URL rewritten to reach the application's server. */
  static String local(App app, String url) {
    return url.replace(PUBLIC, "http://127.0.0.1:" + app.get(HttpServer.class).port());
  }
}
