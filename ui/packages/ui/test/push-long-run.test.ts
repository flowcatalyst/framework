// useLongRun and FwLongRun (docs/contracts/long-running-operations.md section 18): a run read, kept
// current by `long-run.changed` pushes on the topic its view names, no longer followed once final,
// cancelled through the application's call.
import ui from "@nuxt/ui/vue-plugin";
import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it } from "vitest";
import { computed, effectScope, nextTick, shallowRef } from "vue";
import type { EffectScope } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import FwLongRun from "../src/components/FwLongRun.vue";
import { longRunVersion, useLongRun } from "../src/push/index.ts";
import type { LiveStatus, LongRun, LongRunOptions, LongRunView, PushHub } from "../src/push/index.ts";
import { Host, pushEvent, settle, sse, until } from "./push-host.ts";

const TOPIC = "orders:long-run:usr_ann:run_1";

function view(over: Partial<LongRunView> = {}): LongRunView {
  return {
    id: "run_1",
    kind: "orders-export",
    state: "RUNNING",
    createdAt: "2026-12-04T09:00:00Z",
    updatedAt: "2026-12-04T09:00:01Z",
    cancelRequested: false,
    canCancel: true,
    steps: 0,
    progress: { done: 0, total: 3 },
    topic: TOPIC,
    ...over,
  };
}

const changed = (n: number, data: { state: string; steps: number; done?: number }, id = "run_1"): string =>
  pushEvent(n, TOPIC, { id, kind: "orders-export", done: data.done ?? data.steps, total: 3, ...data }, "long-run.changed");

const scopes: EffectScope[] = [];
afterEach(() => {
  for (const s of scopes.splice(0)) {
    s.stop();
  }
});

function make(hub: PushHub, options: Omit<LongRunOptions, "hub">): LongRun {
  const scope = effectScope();
  scopes.push(scope);
  const made = scope.run(() => useLongRun({ ...options, hub }));
  if (made === undefined) {
    throw new Error("scope inactive");
  }
  return made;
}

/** A server's run: what `load` answers. */
class Server {
  current: LongRunView;
  reads = 0;
  constructor(initial: LongRunView) {
    this.current = initial;
  }
  readonly load = (): Promise<LongRunView> => {
    this.reads += 1;
    return Promise.resolve(this.current);
  };
}

describe("useLongRun", () => {
  it("subscribes to the view's topic, reads, and reads again on a push for the run", async () => {
    const host = new Host();
    const hub = host.hub();
    const server = new Server(view());
    const run = make(hub, { initial: view(), load: server.load });
    await until(() => run.status.value === "live", "live");
    expect(host.subscribes[0]?.topics).toEqual([TOPIC]);
    expect(server.reads).toBe(1);

    // the same version, another run's push and another type are not a reason to read
    host.send(changed(1, { state: "RUNNING", steps: 0 }) + changed(2, { state: "RUNNING", steps: 5 }, "run_2") + pushEvent(3, TOPIC, { id: "run_1", steps: 9, state: "RUNNING" }, "other.type"));
    await settle();
    expect(server.reads).toBe(1);

    server.current = view({ steps: 1, progress: { done: 1, total: 3 } });
    host.send(changed(4, { state: "RUNNING", steps: 1 }));
    await until(() => run.view.value?.steps === 1, "a read after the push");
    expect(server.reads).toBe(2);
  });

  it("without a view in hand, the first read finds the topic, then it subscribes and reads again", async () => {
    const host = new Host();
    const hub = host.hub();
    const server = new Server(view());
    const run = make(hub, { load: server.load });
    expect(run.view.value).toBeNull();
    await until(() => run.status.value === "live" && server.reads === 2, "subscribed and read again");
    expect(host.subscribes[0]?.topics).toEqual([TOPIC]);
    expect(run.view.value?.id).toBe("run_1");
  });

  it("a view without a topic is read and nothing is subscribed", async () => {
    const host = new Host();
    const hub = host.hub();
    const untopical: LongRunView = {
      id: "run_1",
      kind: "orders-export",
      state: "RUNNING",
      createdAt: "2026-12-04T09:00:00Z",
      updatedAt: "2026-12-04T09:00:01Z",
      cancelRequested: false,
      canCancel: true,
      steps: 0,
      progress: { done: 0, total: 3 },
    };
    const server = new Server(untopical);
    const run = make(hub, { load: server.load });
    await until(() => run.view.value !== null, "read");
    await settle();
    expect(host.subscribes).toHaveLength(0);
    expect(server.reads).toBe(1);
  });

  it("reads again on reset", async () => {
    const host = new Host();
    const hub = host.hub();
    const server = new Server(view());
    const run = make(hub, { initial: view(), load: server.load });
    await until(() => run.status.value === "live", "live");
    server.current = view({ steps: 2, progress: { done: 2, total: 3 } });
    host.send(sse("8", "reset", { reason: "retention", latest: 8 }));
    await until(() => run.view.value?.steps === 2, "read again");
  });

  it("stops following when the run is final, and does not start for a final view", async () => {
    const host = new Host();
    const hub = host.hub();
    const server = new Server(view());
    const run = make(hub, { initial: view(), load: server.load });
    await until(() => run.status.value === "live", "live");
    server.current = view({ state: "SUCCEEDED", steps: 3, progress: { done: 3, total: 3 }, canCancel: false });
    host.send(changed(1, { state: "SUCCEEDED", steps: 3 }));
    await until(() => run.final.value, "final");
    expect(run.status.value).toBe("stopped");
    await until(() => hub.state.value === "stopped", "the topic released");

    const other = new Host();
    const done = make(other.hub(), { initial: view({ state: "FAILED", canCancel: false }), load: server.load });
    await settle();
    expect(done.status.value).toBe("stopped");
    expect(other.subscribes).toHaveLength(0);
  });

  it("cancel keeps the view it is answered and reads again", async () => {
    const host = new Host();
    const hub = host.hub();
    const server = new Server(view());
    let cancels = 0;
    const marked = view({ cancelRequested: true, canCancel: false });
    const run = make(hub, {
      initial: view(),
      load: server.load,
      cancel: () => {
        cancels += 1;
        server.current = marked;
        return Promise.resolve(marked);
      },
    });
    await until(() => run.status.value === "live", "live");
    await run.cancel();
    expect(cancels).toBe(1);
    expect(run.view.value?.cancelRequested).toBe(true);
    await until(() => server.reads === 2, "read again");
    expect(run.view.value?.canCancel).toBe(false);
    expect(run.cancelling.value).toBe(false);
  });

  it("the version rises with every push of a run", () => {
    const pushes = [
      ["RUNNING", 0],
      ["RUNNING", 1],
      ["RUNNING", 2],
      ["SUCCEEDED", 3],
    ] as const;
    const versions = pushes.map(([state, steps]) => longRunVersion(steps, state));
    expect(longRunVersion(0, "QUEUED")).toBeLessThan(versions[0] ?? 0);
    expect([...versions].sort((a, b) => a - b)).toEqual(versions);
    expect(new Set(versions).size).toBe(versions.length);
    // a final change at the same steps (a cancel, a time-out) is higher than the step before it
    expect(longRunVersion(2, "CANCELLED")).toBeGreaterThan(longRunVersion(2, "RUNNING"));
    expect(longRunVersion(2, "FAILED")).toBeGreaterThan(longRunVersion(2, "RUNNING"));
  });
});

// ---- FwLongRun ---------------------------------------------------------------------------------

function router() {
  return createRouter({ history: createMemoryHistory(), routes: [{ path: "/", component: { render: () => null } }] });
}

/** A run held still: the component's states without a stream. */
function still(v: LongRunView | null, onCancel: () => void = () => undefined): LongRun {
  const held = shallowRef<LongRunView | null>(v);
  return {
    view: held,
    status: computed<LiveStatus>(() => "stopped"),
    final: computed(() => false),
    cancelling: shallowRef<boolean>(false),
    error: shallowRef<unknown>(null),
    cancel: () => {
      onCancel();
      return Promise.resolve();
    },
    reload: () => Promise.resolve(),
    stop: () => undefined,
  };
}

function render(run: LongRun, props: Record<string, unknown> = {}) {
  return mount(FwLongRun, { props: { run, title: "Orders export", ...props }, global: { plugins: [ui, router()] } });
}

describe("FwLongRun", () => {
  it("a running run: the state, the bar, the count and Cancel", () => {
    const w = render(still(view({ steps: 1, progress: { done: 1, total: 3 } })));
    expect(w.get("[data-testid=fw-long-run]").attributes("data-state")).toBe("running");
    expect(w.get("[role=status]").text()).toBe("Running");
    expect(w.find("[data-testid=fw-long-run-bar]").exists()).toBe(true);
    expect(w.get("[data-testid=fw-long-run-count]").text()).toBe("1 of 3");
    expect(w.get("[data-testid=fw-long-run-cancel]").text()).toBe("Cancel");
    expect(w.find("[data-testid=fw-long-run-result]").exists()).toBe(false);
  });

  it("Cancel only with canCancel, while active and not yet asked for", () => {
    expect(render(still(view({ canCancel: false }))).find("[data-testid=fw-long-run-cancel]").exists()).toBe(false);
    const stopping = render(still(view({ cancelRequested: true, canCancel: false })));
    expect(stopping.find("[data-testid=fw-long-run-cancel]").exists()).toBe(false);
    expect(stopping.get("[data-testid=fw-long-run-stopping]").text()).toBe("Stopping after the current step.");
    expect(render(still(view({ state: "SUCCEEDED", canCancel: true }))).find("[data-testid=fw-long-run-cancel]").exists()).toBe(false);
  });

  it("Cancel calls the run's cancel", async () => {
    let cancelled = 0;
    const w = render(still(view(), () => (cancelled += 1)));
    await w.get("[data-testid=fw-long-run-cancel]").trigger("click");
    expect(cancelled).toBe(1);
  });

  it("queued, unknown total, retrying", () => {
    const queued = render(still(view({ state: "QUEUED", progress: { done: 0, total: 0 } })));
    expect(queued.get("[role=status]").text()).toBe("Waiting to start");
    expect(queued.find("[data-testid=fw-long-run-count]").exists()).toBe(false);
    expect(queued.find("[data-testid=fw-long-run-bar]").exists()).toBe(true);
    expect(render(still(view({ progress: { done: 40, total: 0 } }))).get("[data-testid=fw-long-run-count]").text()).toBe("40 done");
    const retrying = render(still(view({ stepFailures: 1, nextAttemptAt: "2026-12-04T09:01:00Z" })));
    expect(retrying.get("[data-testid=fw-long-run-retrying]").text()).toBe("A step failed. It will be tried again.");
  });

  it("succeeded: no bar, the result link from the view, the file name or the default label", () => {
    const href = "/api/long-runs/run_1/result";
    const w = render(still(view({ state: "SUCCEEDED", canCancel: false, progress: { done: 3, total: 3 }, resultObject: { bytes: 10, fileName: "orders.csv", href } })));
    expect(w.find("[data-testid=fw-long-run-bar]").exists()).toBe(false);
    expect(w.get("[role=status]").text()).toBe("Finished");
    const link = w.get("[data-testid=fw-long-run-result]");
    expect(link.attributes("href")).toBe(href);
    expect(link.text()).toBe("orders.csv");
    expect(render(still(view({ state: "SUCCEEDED", resultObject: { bytes: 10, href } }))).get("[data-testid=fw-long-run-result]").text()).toBe("Download the result");
    // no href, no link: the component never builds one
    expect(render(still(view({ state: "SUCCEEDED", resultObject: { bytes: 10, fileName: "orders.csv" } }))).find("[data-testid=fw-long-run-result]").exists()).toBe(false);
  });

  it("failed and cancelled", () => {
    const failed = render(still(view({ state: "FAILED", canCancel: false, error: { code: "REPORT_EMPTY", message: "There are no orders to report on." } })));
    expect(failed.get("[role=status]").text()).toBe("Failed");
    expect(failed.get("[data-testid=fw-long-run-error]").text()).toContain("The work did not finish.");
    expect(failed.get("[data-testid=fw-long-run-error]").text()).toContain("There are no orders to report on.");
    const cancelled = render(still(view({ state: "CANCELLED", cancelRequested: true, canCancel: false })));
    expect(cancelled.get("[role=status]").text()).toBe("Cancelled");
    expect(cancelled.find("[data-testid=fw-long-run-stopping]").exists()).toBe(false);
  });

  it("the title and the words can be given", () => {
    const w = render(still(view()), { title: undefined, labels: { cancel: "Kanselleer", states: { QUEUED: "Wag", RUNNING: "Besig", SUCCEEDED: "Klaar", FAILED: "Misluk", CANCELLED: "Gekanselleer" } } });
    expect(w.text()).toContain("Background work");
    expect(w.get("[role=status]").text()).toBe("Besig");
    expect(w.get("[data-testid=fw-long-run-cancel]").text()).toBe("Kanselleer");
  });

  it("a push re-renders it", async () => {
    const host = new Host();
    const hub = host.hub();
    const server = new Server(view());
    const run = make(hub, { initial: view(), load: server.load });
    const w = render(run);
    await until(() => run.status.value === "live", "live");
    expect(w.get("[data-testid=fw-long-run-count]").text()).toBe("0 of 3");

    server.current = view({ steps: 2, progress: { done: 2, total: 3 } });
    host.send(changed(1, { state: "RUNNING", steps: 2 }));
    await until(() => run.view.value?.steps === 2, "read");
    await nextTick();
    expect(w.get("[data-testid=fw-long-run-count]").text()).toBe("2 of 3");

    server.current = view({ state: "SUCCEEDED", steps: 3, canCancel: false, progress: { done: 3, total: 3 }, resultObject: { bytes: 1, href: "/api/long-runs/run_1/result" } });
    host.send(changed(2, { state: "SUCCEEDED", steps: 3 }));
    await until(() => run.final.value, "final");
    await nextTick();
    expect(w.get("[role=status]").text()).toBe("Finished");
    expect(w.find("[data-testid=fw-long-run-cancel]").exists()).toBe(false);
    expect(w.get("[data-testid=fw-long-run-result]").attributes("href")).toBe("/api/long-runs/run_1/result");
    w.unmount();
  });
});
