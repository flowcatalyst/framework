/**
 * Long-running operations (long-running operations contract): work a caller waits minutes for (an
 * export, an import, a bulk change) as a <em>run</em>. A kind is declared once ({@link
 * io.flowcatalyst.framework.longrun.Kind}) with a step function ({@link
 * io.flowcatalyst.framework.longrun.LongRuns#handle}); a use case starts a run with one plan step
 * ({@link io.flowcatalyst.framework.longrun.LongRuns#start}); the run's own dispatch jobs, delivered
 * to the named dispatch endpoint {@code long-runs}, work it in bounded steps, each in its own
 * transaction with its checkpoint; a durable timer ends it at its time limit; callers read, list and
 * cancel it through the module's routes.
 *
 * <p>The receiving half, which tells the module where the platform delivers the jobs and registers
 * the endpoint's handler, is {@code LongRunReceiverModule} in {@code framework-flowcatalyst}. Without
 * the platform, in {@code local} and {@code test} only, the module delivers the jobs itself ({@link
 * io.flowcatalyst.framework.longrun.LongRunModule.Builder#localDelivery()}); a test decides what is
 * delivered and when with {@link io.flowcatalyst.framework.longrun.LongRunTestPlatform}.
 *
 * <p>The table {@code fw_long_runs} and its migration are shared byte for byte with the Go framework
 * ({@code go/longrun}), so the two run the same records.
 */
@NullMarked
package io.flowcatalyst.framework.longrun;

import org.jspecify.annotations.NullMarked;
