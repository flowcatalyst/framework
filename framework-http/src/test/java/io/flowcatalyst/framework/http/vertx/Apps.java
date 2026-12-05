package io.flowcatalyst.framework.http.vertx;

import io.flowcatalyst.framework.core.AppOptions;
import io.flowcatalyst.framework.core.Boot;
import io.flowcatalyst.framework.core.FwApp;
import io.flowcatalyst.framework.core.Running;
import io.flowcatalyst.framework.http.Http;
import io.flowcatalyst.framework.http.Routes;
import java.nio.file.Path;
import java.util.HashMap;
import java.util.Map;
import java.util.function.BiConsumer;
import java.util.function.Consumer;

/** Starts applications with a real server on port 0. */
final class Apps {

  private Apps() {}

  static Map<String, String> env(String... kv) {
    Map<String, String> env = new HashMap<>();
    env.put("HTTP_PORT", "0");
    env.put("HTTP_HOST", "127.0.0.1");
    for (int i = 0; i < kv.length; i += 2) {
      env.put(kv[i], kv[i + 1]);
    }
    return env;
  }

  static Running<Http.Server> start(Path dir, Map<String, String> env, Consumer<Routes> registrar) {
    return start(dir, env, registrar, (boot, http) -> {});
  }

  static Running<Http.Server> start(
      Path dir,
      Map<String, String> env,
      Consumer<Routes> registrar,
      BiConsumer<Boot, Http.Server> extra) {
    FwApp app = FwApp.create("test", AppOptions.builder().configDirectory(dir).environment(env).build());
    Http.declare(app);
    return app.start(
        boot -> {
          Http.Server http = Http.build(boot);
          registrar.accept(http.routes().forModule("test"));
          extra.accept(boot, http);
          return http;
        });
  }

  static String url(Running<Http.Server> app, String path) {
    return "http://127.0.0.1:" + app.services().port() + path;
  }
}
