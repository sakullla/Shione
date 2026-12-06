// Options of the "backends available in group" picker in group space
// management. Pure so `node --test` can run it (see groupBackends.test.ts).
import { sourceText, type Translate } from "./itemAvailability.ts";

export interface AllocatedBackendLike {
  id: string;
  name?: string;
  state?: string;
  enabled: boolean;
  hidden?: boolean;
}

export interface GroupBackendOption {
  id: string;
  label: string;
  /** Only set when the backend is named; a placeholder shows no state. */
  state?: string;
}

/** One option per allocated backend ID, in allocation order. Backends the
 *  server does not name (hidden for a non-instance-administrator, or deleted)
 *  get a neutral numbered placeholder and no state; their checked state is
 *  kept by the caller, so saving never drops them silently. */
export function groupBackendOptions(
  granted: string[],
  allocated: AllocatedBackendLike[] | undefined,
  t: Translate = sourceText
): GroupBackendOption[] {
  const byId = new Map((allocated ?? []).map((b) => [b.id, b] as const));
  let unnamed = 0;
  return granted.map((id) => {
    const b = byId.get(id);
    if (b?.name) return { id, label: b.name, state: b.state };
    return { id, label: t("不可用节点 {0}", ++unnamed) };
  });
}
