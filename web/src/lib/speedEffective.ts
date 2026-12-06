// Pure helpers for computing effective speed durations and thread counts across
// a set of selected backends, matching control.combineSpeed semantics.

export interface EffectiveSpeedLike {
  default_download_seconds?: number;
  default_upload_seconds?: number;
  max_download_seconds?: number;
  max_upload_seconds?: number;
  default_download_threads?: number;
  default_upload_threads?: number;
  max_download_threads?: number;
  max_upload_threads?: number;
}

export interface ResolvedSpeed {
  default_download_seconds: number;
  default_upload_seconds: number;
  max_download_seconds: number;
  max_upload_seconds: number;
  default_download_threads: number;
  default_upload_threads: number;
  max_download_threads: number;
  max_upload_threads: number;
}

export const ENGINE_DEFAULT_SECONDS = 15;
export const ENGINE_DEFAULT_THREADS = 1;
export const ENGINE_MAX_THREADS = 32;

function minLimit(a: number, b: number): number {
  if (a <= 0) return b > 0 ? b : 0;
  if (b <= 0) return a;
  return Math.min(a, b);
}

function normalizeOne(e?: EffectiveSpeedLike | null): ResolvedSpeed {
  const maxDlSec = Math.max(0, Math.floor(e?.max_download_seconds || 0));
  const maxUlSec = Math.max(0, Math.floor(e?.max_upload_seconds || 0));
  const maxDlT = Math.min(
    ENGINE_MAX_THREADS,
    Math.max(0, Math.floor(e?.max_download_threads || 0))
  );
  const maxUlT = Math.min(
    ENGINE_MAX_THREADS,
    Math.max(0, Math.floor(e?.max_upload_threads || 0))
  );

  let defDlSec =
    e?.default_download_seconds && e.default_download_seconds > 0
      ? Math.floor(e.default_download_seconds)
      : ENGINE_DEFAULT_SECONDS;
  let defUlSec =
    e?.default_upload_seconds && e.default_upload_seconds > 0
      ? Math.floor(e.default_upload_seconds)
      : ENGINE_DEFAULT_SECONDS;
  let defDlT = Math.min(
    ENGINE_MAX_THREADS,
    e?.default_download_threads && e.default_download_threads > 0
      ? Math.floor(e.default_download_threads)
      : ENGINE_DEFAULT_THREADS
  );
  let defUlT = Math.min(
    ENGINE_MAX_THREADS,
    e?.default_upload_threads && e.default_upload_threads > 0
      ? Math.floor(e.default_upload_threads)
      : ENGINE_DEFAULT_THREADS
  );

  if (maxDlSec > 0 && defDlSec > maxDlSec) defDlSec = maxDlSec;
  if (maxUlSec > 0 && defUlSec > maxUlSec) defUlSec = maxUlSec;
  if (maxDlT > 0 && defDlT > maxDlT) defDlT = maxDlT;
  if (maxUlT > 0 && defUlT > maxUlT) defUlT = maxUlT;

  return {
    default_download_seconds: defDlSec,
    default_upload_seconds: defUlSec,
    max_download_seconds: maxDlSec,
    max_upload_seconds: maxUlSec,
    default_download_threads: defDlT,
    default_upload_threads: defUlT,
    max_download_threads: maxDlT,
    max_upload_threads: maxUlT,
  };
}

/**
 * combineEffectiveSpeed resolves the effective defaults and maximums for the
 * currently selected backends. It uses the smallest default and smallest
 * non-zero maximum across selected configurable backends so a single user
 * value is accepted by every selected backend.
 */
export function combineEffectiveSpeed(
  selectedBackends: readonly string[],
  perBackend?: Record<string, EffectiveSpeedLike | undefined> | null,
  fallback?: EffectiveSpeedLike | null
): ResolvedSpeed {
  const entries: ResolvedSpeed[] = [];
  if (perBackend) {
    for (const id of selectedBackends) {
      const entry = perBackend[id];
      if (entry) entries.push(normalizeOne(entry));
    }
  }
  if (entries.length === 0) {
    return normalizeOne(fallback);
  }
  let acc = entries[0];
  for (let i = 1; i < entries.length; i++) {
    const cur = entries[i];
    acc = {
      default_download_seconds: Math.min(
        acc.default_download_seconds,
        cur.default_download_seconds
      ),
      default_upload_seconds: Math.min(
        acc.default_upload_seconds,
        cur.default_upload_seconds
      ),
      max_download_seconds: minLimit(
        acc.max_download_seconds,
        cur.max_download_seconds
      ),
      max_upload_seconds: minLimit(
        acc.max_upload_seconds,
        cur.max_upload_seconds
      ),
      default_download_threads: Math.min(
        acc.default_download_threads,
        cur.default_download_threads
      ),
      default_upload_threads: Math.min(
        acc.default_upload_threads,
        cur.default_upload_threads
      ),
      max_download_threads: minLimit(
        acc.max_download_threads,
        cur.max_download_threads
      ),
      max_upload_threads: minLimit(
        acc.max_upload_threads,
        cur.max_upload_threads
      ),
    };
  }
  return acc;
}

/** Returns quick-pick thread choices (1 / 4 / 8) filtered by an optional max limit. */
export function allowedThreadPresets(maxThreads?: number): number[] {
  const cap =
    maxThreads && maxThreads > 0
      ? Math.min(ENGINE_MAX_THREADS, maxThreads)
      : ENGINE_MAX_THREADS;
  return [1, 4, 8].filter((n) => n <= cap);
}
