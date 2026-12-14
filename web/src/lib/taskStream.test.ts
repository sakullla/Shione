import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  mergeTaskMeasurements,
  nextReconnectDelayMs,
  subscribeTaskStream,
  type EventSourceLike,
  type TaskStreamMode,
} from "./taskStream.ts";

class FakeEventSource implements EventSourceLike {
  static instances: FakeEventSource[] = [];
  url: string;
  closed = false;
  listeners = new Map<string, ((ev: { data?: string }) => void)[]>();

  constructor(url: string) {
    this.url = url;
    FakeEventSource.instances.push(this);
  }

  addEventListener(type: string, listener: (ev: { data?: string }) => void) {
    const list = this.listeners.get(type) || [];
    list.push(listener);
    this.listeners.set(type, list);
  }

  emit(type: string, data?: string) {
    for (const fn of this.listeners.get(type) || []) {
      fn({ data });
    }
  }

  close() {
    this.closed = true;
  }
}

describe("mergeTaskMeasurements", () => {
  it("idempotently updates existing (backend_id, node_id, item_id) and appends new ones", () => {
    const initial = {
      task_id: "t1",
      measurements: [
        { backend_id: "b1", node_id: "n1", item_id: "latency.tcp", value: 120 },
        { backend_id: "b1", node_id: "n2", item_id: "latency.tcp", value: 200 },
      ],
    };
    const merged = mergeTaskMeasurements(initial, [
      { backend_id: "b1", node_id: "n1", item_id: "latency.tcp", value: 95 },
      { backend_id: "b1", node_id: "n1", item_id: "bandwidth.download", value: 50 },
      { backend_id: "b2", node_id: "n1", item_id: "latency.tcp", value: 88 },
    ]);
    assert.equal(initial.measurements[0].value, 120, "does not mutate previous result");
    assert.equal(merged.measurements.length, 4);
    assert.equal(merged.measurements[0].value, 95);
    assert.equal(merged.measurements[1].value, 200);
    assert.equal(merged.measurements[2].item_id, "bandwidth.download");
    assert.equal(merged.measurements[3].backend_id, "b2");
  });
});

describe("nextReconnectDelayMs", () => {
  it("uses 1s -> 2s -> 4s exponential backoff capped at 4s", () => {
    assert.equal(nextReconnectDelayMs(1), 1000);
    assert.equal(nextReconnectDelayMs(2), 2000);
    assert.equal(nextReconnectDelayMs(3), 4000);
    assert.equal(nextReconnectDelayMs(4), 4000);
  });
});

describe("subscribeTaskStream", () => {
  it("processes SSE status, measurements, and done events and closes on terminal state", () => {
    FakeEventSource.instances = [];
    const statuses: string[] = [];
    const measurements: number[] = [];
    let doneState = "";
    const modes: TaskStreamMode[] = [];

    const handle = subscribeTaskStream<{ state: string }, { backend_id: string; node_id: string; item_id: string; value: number }>({
      eventsUrl: "/v1/tasks/t1/events",
      EventSourceCtor: FakeEventSource,
      documentRef: null,
      pollFn: async () => {},
      onStatus: (s) => statuses.push(s.state),
      onMeasurements: (p) => measurements.push(p.measurements.length),
      onDone: (s) => {
        doneState = s.state;
      },
      onModeChange: (m) => modes.push(m),
    });

    assert.equal(FakeEventSource.instances.length, 1);
    const es = FakeEventSource.instances[0];
    es.emit("status", JSON.stringify({ state: "running" }));
    es.emit(
      "measurements",
      JSON.stringify({
        task_id: "t1",
        backend_id: "b1",
        measurements: [{ backend_id: "b1", node_id: "n1", item_id: "latency.tcp", value: 42 }],
      })
    );
    es.emit("done", JSON.stringify({ state: "completed" }));

    assert.deepEqual(statuses, ["running", "completed"]);
    assert.deepEqual(measurements, [1]);
    assert.equal(doneState, "completed");
    assert.equal(es.closed, true);
    assert.equal(modes[0], "sse");
    handle.close();
  });

  it("retries with exponential backoff and falls back to 1.5s polling after 3 consecutive SSE errors", async () => {
    FakeEventSource.instances = [];
    const scheduled: { id: number; ms: number; fn: () => void }[] = [];
    let nextTimerId = 1;
    const modes: TaskStreamMode[] = [];
    let pollCalls = 0;

    const handle = subscribeTaskStream({
      eventsUrl: "/v1/tasks/t2/events",
      EventSourceCtor: FakeEventSource,
      documentRef: null,
      setTimeoutFn: (fn, ms) => {
        const id = nextTimerId++;
        scheduled.push({ id, ms, fn });
        return id;
      },
      clearTimeoutFn: (id) => {
        const idx = scheduled.findIndex((t) => t.id === id);
        if (idx >= 0) scheduled.splice(idx, 1);
      },
      pollFn: async () => {
        pollCalls++;
        return { terminal: pollCalls >= 2 };
      },
      onStatus: () => {},
      onModeChange: (m) => modes.push(m),
    });

    // Error 1 -> schedule 1000ms reconnect
    FakeEventSource.instances[0].emit("error");
    assert.equal(handle.getMode(), "reconnecting");
    assert.equal(scheduled[0].ms, 1000);
    scheduled.shift()!.fn();

    // Error 2 -> schedule 2000ms reconnect
    FakeEventSource.instances[1].emit("error");
    assert.equal(scheduled[0].ms, 2000);
    scheduled.shift()!.fn();

    // Error 3 -> immediate fallback to polling
    FakeEventSource.instances[2].emit("error");
    assert.equal(handle.getMode(), "polling");
    assert.deepEqual(modes, ["sse", "reconnecting", "polling"]);

    // Wait microtask for first pollFn() completion
    await Promise.resolve();
    await Promise.resolve();
    assert.equal(pollCalls, 1);
    assert.equal(scheduled[0].ms, 1500);

    // Trigger 2nd poll which returns terminal: true -> stops scheduling
    scheduled.shift()!.fn();
    await Promise.resolve();
    await Promise.resolve();
    assert.equal(pollCalls, 2);
    assert.equal(scheduled.length, 0);
    handle.close();
  });

  it("falls back directly to polling when EventSource is unavailable", async () => {
    let polls = 0;
    const modes: TaskStreamMode[] = [];
    const handle = subscribeTaskStream({
      eventsUrl: "/v1/tasks/t3/events",
      EventSourceCtor: null,
      documentRef: null,
      setTimeoutFn: () => 1,
      clearTimeoutFn: () => {},
      pollFn: async () => {
        polls++;
        return { terminal: true };
      },
      onStatus: () => {},
      onModeChange: (m) => modes.push(m),
    });

    await Promise.resolve();
    assert.equal(polls, 1);
    assert.deepEqual(modes, ["polling"]);
    handle.close();
  });
});
