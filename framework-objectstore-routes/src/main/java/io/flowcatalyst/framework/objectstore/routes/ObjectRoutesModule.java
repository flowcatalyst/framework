package io.flowcatalyst.framework.objectstore.routes;

import io.flowcatalyst.framework.core.App;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.http.HttpException;
import io.flowcatalyst.framework.http.Method;
import io.flowcatalyst.framework.http.Request;
import io.flowcatalyst.framework.http.Response;
import io.flowcatalyst.framework.http.RouteOptions;
import io.flowcatalyst.framework.http.Routes;
import io.flowcatalyst.framework.objectstore.ObjectStoreCapabilities;
import io.flowcatalyst.framework.objectstore.ObjectStores;
import io.flowcatalyst.framework.objectstore.ObjectStream;
import io.flowcatalyst.framework.objectstore.Part;
import io.flowcatalyst.framework.objectstore.SignedRequest;
import io.flowcatalyst.framework.objectstore.SignedUrlCheck;
import io.flowcatalyst.framework.objectstore.Upload;
import io.flowcatalyst.framework.objectstore.UploadResult;
import io.flowcatalyst.framework.objectstore.WriteOptions;
import java.io.IOException;
import java.io.InputStream;
import java.util.Objects;
import java.util.Optional;

/**
 * Serves the signed URLs of the {@code memory} and {@code folder} object stores (object-stores
 * contract section 13): {@code GET} and {@code PUT {object-stores.signed-urls.path}/{store}}, which
 * verify the URL's signature and then read or write the store. The {@code s3} driver's URLs go to
 * S3 and never come here.
 *
 * <pre>{@code
 * App.builder()
 *     .module(ObjectStoresModule.builder().store("uploads", ObjectStoreFactories.memory()).build())
 *     .module(new ObjectRoutesModule())
 *     .module(new JettyHttpModule())
 *     .start();
 * }</pre>
 *
 * <p>The routes take no session, no bearer token and no {@code Context}: the signature is the only
 * credential, and a cookie or {@code Authorization} header is not read. The {@code PUT} route's body
 * limit is the largest stream limit among the stores it serves, not {@code http.max-body-bytes}.
 * Mounting it with only s3 stores is harmless: every request is refused.
 */
public final class ObjectRoutesModule implements Module {

  /** The module id. */
  public static final String ID = "object-store-routes";

  /** The code of a request that is not a URL this application signed. */
  public static final String CODE_INVALID = "SIGNED_URL_INVALID";

  /** The code of a URL this application signed that has expired. */
  public static final String CODE_EXPIRED = "SIGNED_URL_EXPIRED";

  /** The module: no options. */
  public ObjectRoutesModule() {}

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void boot(App app) {
    ObjectStores stores = app.get(ObjectStores.class);
    Routes routes = app.get(Routes.class).forModule(ID);
    String pattern = stores.signedPath() + "/{store}";
    routes.get(pattern, request -> read(stores, request));
    routes.put(pattern, request -> write(stores, request), RouteOptions.none().maxBodyBytes(Math.max(stores.maxSignedBody(), 1)));
  }

  /** Checks the request's signature and answers what it allows. */
  private static SignedRequest verify(ObjectStores stores, Request request) {
    SignedUrlCheck check = stores.verifySignedRequest(request.method().name(), request.pathParam("store"), request.rawQuery());
    return switch (check) {
      case SignedUrlCheck.Allowed a -> a.request();
      case SignedUrlCheck.Expired e -> throw new HttpException(403, CODE_EXPIRED, "the signed URL has expired; ask for a new one");
      // The reason is not sent: it would tell a prober which part of a forged URL to change.
      case SignedUrlCheck.Invalid i -> throw invalid();
    };
  }

  private static HttpException invalid() {
    return new HttpException(403, CODE_INVALID, "the URL is not a valid signed URL of this application");
  }

  /**
   * {@code GET} (and {@code HEAD}): the value, as a download when the URL was signed with a name.
   * The bytes were uploaded by someone and are served from the application's own origin, so the
   * answer may not be sniffed, runs nothing and is not cached. {@code Range} is not honoured.
   */
  private static Response read(ObjectStores stores, Request request) throws IOException {
    SignedRequest req = verify(stores, request);
    Optional<ObjectStream> found = ObjectStoreCapabilities.open(req.store(), req.key());
    if (found.isEmpty()) {
      throw new HttpException(404, "NOT_FOUND", "there is no value under this key");
    }
    ObjectStream stream = found.get();
    Response response;
    if (request.method() == Method.HEAD) {
      stream.close(); // the dispatcher drops the body of a HEAD answer without writing it
      response = Response.empty(200).header("Content-Type", stream.contentType());
    } else {
      response =
          Response.stream(
              200,
              stream.contentType(),
              out -> {
                // The status is sent: a failure from here on can only end the response short, which
                // the client sees against Content-Length.
                try (InputStream in = stream.body()) {
                  in.transferTo(out);
                }
              });
    }
    response =
        response
            .header("Content-Length", Long.toString(stream.size()))
            .header("X-Content-Type-Options", "nosniff")
            .header("Content-Security-Policy", "sandbox; default-src 'none'")
            .header("Cache-Control", "private, no-store");
    if (!req.downloadName().isEmpty()) {
      response = response.header("Content-Disposition", "attachment; filename=\"" + req.downloadName() + "\"");
    }
    return response;
  }

  /**
   * {@code PUT}: a whole value, or one part of a multipart upload. The body must be exactly the
   * signed length and, for a whole value, carry the signed content type.
   */
  private static Response write(ObjectStores stores, Request request) {
    SignedRequest req = verify(stores, request);
    if (!req.method().equals("PUT")) {
      throw invalid();
    }
    long length = request.contentLength();
    if (length < 0) {
      throw new HttpException(411, "LENGTH_REQUIRED", "a signed write needs a Content-Length");
    }
    if (length != req.size()) {
      throw validation("the body must be exactly the " + req.size() + " bytes the URL was signed for");
    }
    try {
      if (req.isPart()) {
        Upload upload = Objects.requireNonNull(req.upload());
        UploadResult<Part> result = ObjectStoreCapabilities.writePart(req.store(), upload, req.part(), request.body(), req.size());
        return switch (result) {
          case UploadResult.Done<Part> d -> Response.empty(200).header("ETag", d.value().etag());
          case UploadResult.NotFound<Part> n -> throw new HttpException(404, "NOT_FOUND", "there is no such unfinished upload");
        };
      }
      String type = request.header("Content-Type");
      if (type == null || !type.strip().equals(req.contentType())) {
        throw validation("the Content-Type must be exactly the one the URL was signed for: " + req.contentType());
      }
      ObjectStoreCapabilities.write(req.store(), req.key(), request.body(), WriteOptions.of(req.contentType(), req.size()));
      return Response.empty(200);
    } catch (IllegalArgumentException e) {
      throw validation("the body does not match what the URL was signed for");
    }
  }

  private static HttpException validation(String message) {
    return new HttpException(400, "VALIDATION", message);
  }
}
