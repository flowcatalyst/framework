<script setup lang="ts">
// ui-kit long-run.md on Nuxt UI parts (docs/contracts/long-running-operations.md section 18): one run
// that useLongRun keeps current over push. Its state in words (a live region, so a change is
// announced), a bar while the run is active (indeterminate while it waits or while the whole is
// unknown), the count, the retry and stop notes, why it failed, the link to its result, and Cancel
// when the view says this reader may cancel. It maps the view's fields and computes nothing else; the
// result link is the view's `resultObject.href`, never a URL built here. A refused or failed cancel is
// reported by the API runtime's failure toasts.
import UAlert from "@nuxt/ui/components/Alert.vue";
import UBadge from "@nuxt/ui/components/Badge.vue";
import UButton from "@nuxt/ui/components/Button.vue";
import UProgress from "@nuxt/ui/components/Progress.vue";
import { computed, useId } from "vue";
import type { LongRun, LongRunState } from "../push/useLongRun.ts";
import { isFinalLongRunState } from "../push/useLongRun.ts";
import type { LongRunLabels, StatusColor } from "../types.ts";

const { run, title, labels } = defineProps<{
  /** The run, from useLongRun. */
  run: LongRun;
  /** What the run is, for the reader ("Orders export"); default "Background work". */
  title?: string;
  /** The component's words, to translate them; the defaults are the kit catalog's English. */
  labels?: Partial<LongRunLabels>;
}>();

const DEFAULT_LABELS: LongRunLabels = {
  title: "Background work",
  states: { QUEUED: "Waiting to start", RUNNING: "Running", SUCCEEDED: "Finished", FAILED: "Failed", CANCELLED: "Cancelled" },
  count: (done, total) => `${String(done)} of ${String(total)}`,
  countUnknown: (done) => `${String(done)} done`,
  retrying: "A step failed. It will be tried again.",
  stopping: "Stopping after the current step.",
  failed: "The work did not finish.",
  download: "Download the result",
  cancel: "Cancel",
};

const COLORS: Readonly<Record<LongRunState, StatusColor>> = {
  QUEUED: "neutral",
  RUNNING: "info",
  SUCCEEDED: "success",
  FAILED: "error",
  CANCELLED: "warning",
};

const titleId = useId();
const text = computed<LongRunLabels>(() => ({ ...DEFAULT_LABELS, ...labels, states: { ...DEFAULT_LABELS.states, ...labels?.states } }));
const view = computed(() => run.view.value);
const heading = computed(() => title ?? text.value.title);
const active = computed(() => view.value !== null && !isFinalLongRunState(view.value.state));
/** null is an indeterminate bar: a queued run, or a run whose whole is unknown. */
const value = computed<number | null>(() => {
  const v = view.value;
  if (v === null || v.state !== "RUNNING" || v.progress.total <= 0) {
    return null;
  }
  return Math.min(v.progress.done, v.progress.total);
});
const count = computed(() => {
  const v = view.value;
  if (v === null) {
    return "";
  }
  if (v.progress.total > 0) {
    return text.value.count(v.progress.done, v.progress.total);
  }
  return v.progress.done > 0 ? text.value.countUnknown(v.progress.done) : "";
});
const resultHref = computed(() => (view.value?.state === "SUCCEEDED" ? view.value.resultObject?.href : undefined));
const showCancel = computed(() => active.value && view.value?.canCancel === true && !view.value.cancelRequested);

function cancel(): void {
  // The API runtime's failure toasts report a refusal; the view stays as it was.
  run.cancel().catch(() => undefined);
}
</script>

<template>
  <div
    class="flex flex-col gap-2 rounded-lg border border-default bg-default px-4 py-3"
    role="group"
    :aria-labelledby="titleId"
    :data-state="view?.state.toLowerCase() ?? 'loading'"
    data-testid="fw-long-run"
  >
    <div class="flex items-center justify-between gap-2">
      <span :id="titleId" class="min-w-0 font-semibold text-highlighted">{{ heading }}</span>
      <span role="status">
        <UBadge v-if="view" :label="text.states[view.state]" :color="COLORS[view.state]" variant="subtle" data-testid="fw-long-run-state" />
      </span>
    </div>
    <UProgress v-if="view === null || active" :model-value="value" :max="view?.progress.total || 100" :aria-label="heading" size="sm" data-testid="fw-long-run-bar" />
    <p v-if="count" class="m-0 text-xs text-muted tabular-nums" data-testid="fw-long-run-count">{{ count }}</p>
    <p v-if="view?.state === 'RUNNING' && view.nextAttemptAt" class="m-0 text-sm" data-testid="fw-long-run-retrying">{{ text.retrying }}</p>
    <p v-if="active && view?.cancelRequested" class="m-0 text-sm" data-testid="fw-long-run-stopping">{{ text.stopping }}</p>
    <UAlert
      v-if="view?.state === 'FAILED'"
      color="error"
      variant="subtle"
      icon="i-lucide-circle-x"
      :title="text.failed"
      :description="view.error?.message ?? ''"
      data-testid="fw-long-run-error"
    />
    <div v-if="resultHref || showCancel" class="flex flex-wrap gap-2">
      <UButton
        v-if="resultHref"
        :href="resultHref"
        :label="view?.resultObject?.fileName || text.download"
        icon="i-lucide-download"
        color="neutral"
        variant="outline"
        size="sm"
        data-testid="fw-long-run-result"
      />
      <UButton
        v-if="showCancel"
        :label="text.cancel"
        icon="i-lucide-ban"
        color="neutral"
        variant="outline"
        size="sm"
        :loading="run.cancelling.value"
        data-testid="fw-long-run-cancel"
        @click="cancel"
      />
    </div>
  </div>
</template>
