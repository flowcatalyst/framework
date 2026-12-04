package io.flowcatalyst.framework.longrun;

import io.flowcatalyst.framework.objectstore.ObjectKeys;
import io.flowcatalyst.framework.objectstore.StoredObject;
import java.util.regex.Pattern;
import org.jspecify.annotations.Nullable;

/**
 * The large result of a run (contract section 11): a value the step wrote to an object store with
 * the store's own {@code put}. A reader never sees the store or the key: the result route serves the
 * object under the read rule.
 *
 * @param store the store's name ({@code ObjectStoresModule.Builder.store})
 * @param key the key; {@link #key} proposes one
 * @param contentType its media type, or null for the store's default
 * @param fileName the name a download is given, {@code [A-Za-z0-9][A-Za-z0-9._-]{0,99}}, or null for
 *     none
 * @param bytes its size, not negative
 */
public record ResultObject(
    String store, String key, @Nullable String contentType, @Nullable String fileName, long bytes) {

  static final Pattern FILE_NAME = Pattern.compile("[A-Za-z0-9][A-Za-z0-9._-]{0,99}");

  /**
   * The key the module proposes for a run's result object: {@code long-runs/{run}/{fileName}}. A step
   * that is repeated writes the same key, so the write is safe to repeat.
   *
   * @param run the run's id
   * @param fileName the file's name
   * @return the key
   */
  public static String key(String run, String fileName) {
    return "long-runs/" + run + "/" + fileName;
  }

  /** What is wrong with the object, or null when nothing is. */
  @Nullable String problem() {
    if (store.isEmpty()) {
      return "a result object needs the name of its store";
    }
    try {
      ObjectKeys.check(key);
      if (contentType != null && !contentType.isEmpty()) {
        StoredObject.checkContentType(contentType);
      }
    } catch (IllegalArgumentException e) {
      return String.valueOf(e.getMessage());
    }
    if (fileName != null && !fileName.isEmpty() && !FILE_NAME.matcher(fileName).matches()) {
      return "a result object's file name must match [A-Za-z0-9][A-Za-z0-9._-]{0,99}";
    }
    if (bytes < 0) {
      return "a result object's size cannot be negative";
    }
    return null;
  }
}
