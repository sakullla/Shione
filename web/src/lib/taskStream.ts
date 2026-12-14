// SSE incremental task event stream consumer with exponential backoff reconnect
// and automatic 1.5s polling fallback. Zero app imports so `node --test` runs directly.

export const SSE_MAX_CONSECUTIVE_ERRORS = 3;
export const POLL_FALLBACK_INTERVAL_MS = 1500;
export const SSE_RECONNECT_BASE_MS = 1000;
export const SSE_RECONNECT_MAX_MS = 4000;

export type TaskStreamMode = "sse" | "reconnecting" | "polling";

export interface StreamMeasurementLike {
  node_id: string;
  backend_id: string;
  item_id: string;
}

export interface StreamResultLike<
  M extends StreamMeasurementLike = StreamMeasurementLike,
> {
  task_id?: string;
  measurements: M[];
}

export interface StreamStatusLike {
  task_id?: string;
  state?: string;
}

export interface TaskMeasurementsPayload<
  M extends StreamMeasurementLike = StreamMeasurementLike,
> {
  task_id: string;
  backend_id?: string;
  measurements: M[];
}

export interface EventSourceLike {
  addEventListener(type: string, listener: (ev: { data?: string }) => void): void;
  removeEventListener?(
    type: string,
    listener: (ev: { data?: string }) => void
  ): void;
  close(): void;
}

export type EventSourceConstructorLike = new (
  url: string,
  init?: { withCredentials?: boolean }
) => EventSourceLike;

export interface DocumentLike {
  hidden: boolean;
  addEventListener(type: string, listener: () => void): void;
  removeEventListener(type: string, listener: () => void): void;
}

export interface TaskStreamOptions<
  TStatus extends StreamStatusLike = StreamStatusLike,
  TMeasurement extends StreamMeasurementLike = StreamMeasurementLike,
> {
  eventsUrl: string;
  pollFn: () => Promise<{ terminal?: boolean } | boolean | void>;
  onStatus: (status: TStatus) => void;
  onMeasurements?: (payload: TaskMeasurementsPayload<TMeasurement>) => void;
  onDone?: (status: TStatus) => void;
  onModeChange?: (mode: TaskStreamMode) => void;
  isTerminal?: (state?: string) => boolean;
  maxErrors?: number;
  pollIntervalMs?: number;
  EventSourceCtor?: EventSourceConstructorLike | null;
  setTimeoutFn?: (fn: () => void, ms: number) => number;
  clearTimeoutFn?: (id: number) => void;
  documentRef?: DocumentLike | null;
}

export interface TaskStreamHandle {
  close(): void;
  getMode(): TaskStreamMode;
}

export function isTerminalTaskState(state?: string): boolean {
  return ["completed", "partial", "failed", "canceled"].includes(
    String(state || "")
  );
}

/**
 * Exponential backoff delay in ms: attempt 1 -> 1000ms, 2 -> 2000ms, 3+ -> 4000ms.
 */
export function nextReconnectDelayMs(attempt: number): number {
  const n = Math.max(1, Math.floor(attempt));
  return Math.min(SSE_RECONNECT_MAX_MS, SSE_RECONNECT_BASE_MS * 2 ** (n - 1));
}

/**
 * Idempotently merges incremental measurements into a TaskResult by
 * (backend_id, node_id, item_id), returning a new object without mutating prev.
 */
export function mergeTaskMeasurements<
  M extends StreamMeasurementLike,
  R extends StreamResultLike<M>,
>(prev: R, incoming: readonly M[]): R {
  if (!incoming || incoming.length === 0) return prev;
  const current = prev.measurements || [];
  const next = current.slice();
  const indexByKey = new Map<string, number>();
  for (let i = 0; i < next.length; i++) {
    const m = next[i];
    indexByKey.set(`${m.backend_id}|${m.node_id}|${m.item_id}`, i);
  }
  for (const m of incoming) {
    const key = `${m.backend_id}|${m.node_id}|${m.item_id}`;
    const existingIdx = indexByKey.get(key);
    if (existingIdx !== undefined) {
      next[existingIdx] = m;
    } else {
      indexByKey.set(key, next.length);
      next.push(m);
    }
  }
  return {
    ...prev,
    measurements: next,
  };
}

/**
 * Subscribes to a task's SSE event stream with exponential backoff reconnect
 * (1s -> 2s -> 4s) and automatic fallback to 1.5s polling after 3 consecutive
 * SSE errors or when EventSource is unavailable.
 */
export function subscribeTaskStream<
  TStatus extends StreamStatusLike = StreamStatusLike,
  TMeasurement extends StreamMeasurementLike = StreamMeasurementLike,
>(opts: TaskStreamOptions<TStatus, TMeasurement>): TaskStreamHandle {
  const checkTerminal = opts.isTerminal || isTerminalTaskState;
  const maxErrors = opts.maxErrors ?? SSE_MAX_CONSECUTIVE_ERRORS;
  const pollInterval = opts.pollIntervalMs ?? POLL_FALLBACK_INTERVAL_MS;
  const setTimer =
    opts.setTimeoutFn ||
    ((fn: () => void, ms: number) => globalThis.setTimeout(fn, ms) as unknown as number);
  const clearTimer =
    opts.clearTimeoutFn ||
    ((id: number) => globalThis.clearTimeout(id as unknown as ReturnType<typeof setTimeout>));
  const doc: DocumentLike | null =
    opts.documentRef !== undefined
      ? opts.documentRef
      : typeof document !== "undefined"
        ? document
        : null;
  const ESCtor: EventSourceConstructorLike | null =
    opts.EventSourceCtor !== undefined
      ? opts.EventSourceCtor
      : typeof EventSource !== "undefined"
        ? (EventSource as unknown as EventSourceConstructorLike)
        : null;

  let closed = false;
  let mode: TaskStreamMode = "sse";
  let consecutiveErrors = 0;
  let es: EventSourceLike | null = null;
  let reconnectTimer: number | null = null;
  let pollTimer: number | null = null;
  let pollInFlight = false;

  const setMode = (next: TaskStreamMode) => {
    if (mode === next) return;
    mode = next;
    opts.onModeChange?.(next);
  };

  const clearTimers = () => {
    if (reconnectTimer !== null) {
      clearTimer(reconnectTimer);
      reconnectTimer = null;
    }
    if (pollTimer !== null) {
      clearTimer(pollTimer);
      pollTimer = null;
    }
  };

  const closeES = () => {
    if (es) {
      try {
        es.close();
      } catch {
        // ignore close errors
      }
      es = null;
    }
  };

  const stopAll = () => {
    if (closed) return;
    closed = true;
    closeES();
    clearTimers();
    doc?.removeEventListener("visibilitychange", onVisibilityChange);
  };

  const schedulePoll = () => {
    if (closed || mode !== "polling" || doc?.hidden) return;
    if (pollTimer !== null) {
      clearTimer(pollTimer);
    }
    pollTimer = setTimer(() => {
      pollTimer = null;
      void runPoll();
    }, pollInterval);
  };

  const runPoll = async () => {
    if (closed || mode !== "polling" || doc?.hidden || pollInFlight) return;
    pollInFlight = true;
    try {
      const res = await opts.pollFn();
      if (closed) return;
      const done =
        typeof res === "boolean"
          ? res
          : Boolean(res && typeof res === "object" && res.terminal);
      if (done) {
        stopAll();
        return;
      }
    } catch {
      // Keep polling on transient network errors
    } finally {
      pollInFlight = false;
    }
    schedulePoll();
  };

  const switchToPolling = () => {
    if (closed) return;
    closeES();
    clearTimers();
    setMode("polling");
    void runPoll();
  };

  const connectSSE = () => {
    if (closed) return;
    if (!ESCtor || !opts.eventsUrl) {
      switchToPolling();
      return;
    }
    closeES();
    let source: EventSourceLike;
    try {
      source = new ESCtor(opts.eventsUrl, { withCredentials: true });
    } catch {
      consecutiveErrors += 1;
      if (consecutiveErrors >= maxErrors) {
        switchToPolling();
      } else {
        setMode("reconnecting");
        reconnectTimer = setTimer(connectSSE, nextReconnectDelayMs(consecutiveErrors));
      }
      return;
    }
    es = source;

    source.addEventListener("open", () => {
      if (closed || es !== source) return;
      consecutiveErrors = 0;
      setMode("sse");
    });

    source.addEventListener("status", (ev) => {
      if (closed || es !== source || !ev.data) return;
      consecutiveErrors = 0;
      setMode("sse");
      try {
        const parsed = JSON.parse(ev.data) as TStatus;
        opts.onStatus(parsed);
        if (checkTerminal(parsed.state)) {
          stopAll();
          opts.onDone?.(parsed);
        }
      } catch {
        // ignore malformed frame
      }
    });

    source.addEventListener("measurements", (ev) => {
      if (closed || es !== source || !ev.data) return;
      consecutiveErrors = 0;
      setMode("sse");
      try {
        const parsed = JSON.parse(ev.data) as TaskMeasurementsPayload<TMeasurement>;
        if (parsed && Array.isArray(parsed.measurements)) {
          opts.onMeasurements?.(parsed);
        }
      } catch {
        // ignore malformed frame
      }
    });

    source.addEventListener("done", (ev) => {
      if (closed || es !== source) return;
      let parsed: TStatus | null = null;
      if (ev.data) {
        try {
          parsed = JSON.parse(ev.data) as TStatus;
        } catch {
          parsed = null;
        }
      }
      stopAll();
      if (parsed) {
        opts.onStatus(parsed);
        opts.onDone?.(parsed);
      }
    });

    source.addEventListener("error", () => {
      if (closed || es !== source) return;
      closeES();
      consecutiveErrors += 1;
      if (consecutiveErrors >= maxErrors) {
        switchToPolling();
        return;
      }
      setMode("reconnecting");
      reconnectTimer = setTimer(() => {
        reconnectTimer = null;
        connectSSE();
      }, nextReconnectDelayMs(consecutiveErrors));
    });
  };

  const onVisibilityChange = () => {
    if (closed) return;
    if (mode === "polling") {
      if (doc?.hidden) {
        if (pollTimer !== null) {
          clearTimer(pollTimer);
          pollTimer = null;
        }
      } else {
        void runPoll();
      }
    }
  };

  doc?.addEventListener("visibilitychange", onVisibilityChange);

  if (!ESCtor || !opts.eventsUrl) {
    mode = "polling";
    opts.onModeChange?.("polling");
    void runPoll();
  } else {
    opts.onModeChange?.("sse");
    connectSSE();
  }

  return {
    close: stopAll,
    getMode: () => mode,
  };
}
