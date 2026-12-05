/**
 * Object stores: put, get and delete bytes by key, in stores named in code and backed by a driver
 * (memory and folder here, S3 in {@code framework-objectstore-s3}).
 *
 * <p>Beside the whole-value operations of {@link io.flowcatalyst.framework.objectstore.ObjectStore},
 * the capabilities of contract sections 10 to 17 are functions of {@link
 * io.flowcatalyst.framework.objectstore.ObjectStoreCapabilities} over optional driver interfaces
 * ({@link io.flowcatalyst.framework.objectstore.Presigner}, {@link
 * io.flowcatalyst.framework.objectstore.Streamer}, {@link
 * io.flowcatalyst.framework.objectstore.Lister}, {@link
 * io.flowcatalyst.framework.objectstore.Multiparter}): signed URLs, streaming, listing and multipart
 * uploads. A driver without one answers {@link
 * io.flowcatalyst.framework.objectstore.ObjectStoreUnsupportedException}.
 */
@org.jspecify.annotations.NullMarked
package io.flowcatalyst.framework.objectstore;
