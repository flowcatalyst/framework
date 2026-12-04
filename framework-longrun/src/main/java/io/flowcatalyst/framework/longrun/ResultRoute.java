package io.flowcatalyst.framework.longrun;

import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.http.Handler;
import io.flowcatalyst.framework.http.HttpErrors;
import io.flowcatalyst.framework.http.Request;
import io.flowcatalyst.framework.http.Response;
import io.flowcatalyst.framework.objectstore.ObjectStore;
import io.flowcatalyst.framework.objectstore.ObjectStores;
import io.flowcatalyst.framework.objectstore.StoredObject;
import java.util.Optional;

/**
 * {@code GET {base}/long-runs/{id}/result}: a run's result object (contract section 11), under the
 * read rule, served through this application.
 *
 * <p>Signed result links (Go's {@code longrun.WithSignedResults}: a {@code 303} to a short-lived
 * signed read URL, so that the bytes go from the store to the caller) are not built in Java: they
 * follow the Java object-store port, which adds the signed URLs to the stores. When it lands, the
 * redirect goes where this class marks it, after the read rule and before the bytes are read.
 */
final class ResultRoute implements Handler {

  /** The answer for a result object that is no longer in its store. */
  static final String RESULT_GONE = "The result of this run is no longer kept.";

  private final LongRuns runs;

  ResultRoute(LongRuns runs) {
    this.runs = runs;
  }

  @Override
  public Response handle(Request request) throws Exception {
    Context cx = request.context();
    RunRow rec = runs.readable(cx, request.pathParam("id"));
    if (rec == null) {
      return HttpErrors.notFound(LongRuns.NO_SUCH_RUN);
    }
    String storeName = rec.objStore();
    String key = rec.objKey();
    if (rec.state() != State.SUCCEEDED || storeName == null || key == null) {
      return HttpErrors.notFound("This run has no result to download.");
    }
    ObjectStores stores = runs.stores();
    if (stores == null) {
      return HttpErrors.notFound("This run has no result to download.");
    }
    ObjectStore store;
    try {
      store = stores.get(storeName);
    } catch (IllegalArgumentException e) {
      throw new IllegalStateException(
          "longrun: the result of run " + rec.id() + " is in a store this application does not have: " + e.getMessage(), e);
    }
    // The seam for signed result links (contract section 11): with the Java object-store port's
    // signed read URLs, a module built to sign results answers a 303 here and reads no bytes.
    Optional<StoredObject> object = store.read(key);
    if (object.isEmpty()) {
      return HttpErrors.notFound(RESULT_GONE);
    }
    String contentType = rec.objType();
    if (contentType == null || contentType.isEmpty()) {
      contentType = object.get().contentType();
    }
    String disposition = "attachment";
    String name = rec.objName();
    if (name != null && ResultObject.FILE_NAME.matcher(name).matches()) {
      disposition += "; filename=\"" + name + "\"";
    }
    return Response.bytes(200, contentType, object.get().content())
        .header("Content-Disposition", disposition)
        .header("X-Content-Type-Options", "nosniff")
        .header("Cache-Control", "private, no-store");
  }
}
