/**
 * Metering (metering contract): meters declared in code ({@link
 * io.flowcatalyst.framework.metering.Meter}), usage recorded by the use case that caused it as one
 * {@code USAGE} row of the outbox ({@link io.flowcatalyst.framework.metering.Meters#record}, a plan
 * step), and quota checks before expensive work ({@link
 * io.flowcatalyst.framework.metering.Meters#check}). The platform owns the counts, the quotas and the
 * statements; the framework holds no counter and no price.
 *
 * <p>The platform's half as the module uses it is {@link
 * io.flowcatalyst.framework.metering.MeteringPlatform}; {@code PlatformMetering} in {@code
 * framework-flowcatalyst} is the real one and also adds the meters to the sync. A test stands in for
 * it with {@link io.flowcatalyst.framework.metering.MeteringTestPlatform}.
 */
@NullMarked
package io.flowcatalyst.framework.metering;

import org.jspecify.annotations.NullMarked;
