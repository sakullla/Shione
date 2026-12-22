import React, {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
} from "react";
import { getLang, setLang, t, type Lang } from "@/i18n";
import { api, apiPost, ApiError, setApiSession } from "@/lib/api";
import {
  getTelegramBridge,
  haptic,
  isMiniApp,
  paintThemeSurface,
} from "@/lib/telegram";
import type {
  Account,
  AuthMeResponse,
  Group,
  SetupStatus,
  SystemInfo,
  TaskListResponse,
  TaskStatus,
} from "@/types/api";

export type BootStage = "loading" | "setup" | "login" | "ready" | "mini-error";

const ACTIVE_TASK_STATES = new Set(["pending", "running", "canceling"]);

function isIsolatedPublicLocation(): boolean {
  if (typeof window === "undefined") return true;
  const path = window.location.pathname || "";
  const hash = window.location.hash || "";
  return (
    path === "/share" ||
    path.startsWith("/share/") ||
    hash.startsWith("#share") ||
    hash.startsWith("#/share") ||
    hash.startsWith("#invite") ||
    hash.startsWith("#/invite")
  );
}

function isHistoryLocation(): boolean {
  if (typeof window === "undefined") return false;
  const hash = window.location.hash || "";
  return hash.startsWith("#history") || hash.startsWith("#/history");
}

function isTaskDetailLocation(): boolean {
  if (typeof window === "undefined") return false;
  const hash = window.location.hash || "";
  return hash.startsWith("#task/") || hash.startsWith("#/task/");
}

export function notifyActiveTasksChanged(): void {
  if (typeof window !== "undefined") {
    window.dispatchEvent(new Event("shione-tasks-changed"));
  }
}

interface AppContextValue {
  stage: BootStage;
  setupInfo: SetupStatus | null;
  loginHint: string;
  miniError: string;
  account: Account | null;
  authSource: string;
  groups: Group[];
  activeGroup: string;
  continuationId: string;
  canManageGroup: boolean;
  systemInfo: SystemInfo | null;
  activeTasks: TaskStatus[];
  theme: "light" | "dark";
  lang: Lang;
  online: boolean;
  setActiveGroup: (groupId: string) => Promise<void>;
  clearContinuation: () => void;
  openLaunchInWorkspace: (launchId: string) => Promise<void>;
  toggleTheme: () => void;
  toggleLang: () => void;
  enterWorkspace: (startParam?: string, miniCsrf?: string) => Promise<void>;
  logout: () => Promise<void>;
  refreshSystem: () => Promise<void>;
  refreshGroups: () => Promise<void>;
  refreshAccount: () => Promise<void>;
  refreshActiveTasks: () => Promise<void>;
}

const AppContext = createContext<AppContextValue | null>(null);

export function useApp(): AppContextValue {
  const ctx = useContext(AppContext);
  if (!ctx) throw new Error("useApp must be used within AppProvider");
  return ctx;
}

export function AppProvider({ children }: { children: React.ReactNode }) {
  const [stage, setStage] = useState<BootStage>("loading");
  const [setupInfo, setSetupInfo] = useState<SetupStatus | null>(null);
  const [loginHint, setLoginHint] = useState("");
  const [miniError, setMiniError] = useState("");
  const [account, setAccount] = useState<Account | null>(null);
  const [authSource, setAuthSource] = useState("");
  const [groups, setGroups] = useState<Group[]>([]);
  const [activeGroup, setActiveGroupState] = useState<string>(() => {
    const p = new URL(window.location.href).searchParams.get("group_id");
    return p || "";
  });
  const [continuationId, setContinuationId] = useState<string>("");
  const [canManageGroup, setCanManageGroup] = useState(false);
  const [systemInfo, setSystemInfo] = useState<SystemInfo | null>(null);
  const [activeTasks, setActiveTasks] = useState<TaskStatus[]>([]);
  const activeTasksSeqRef = useRef(0);
  const activeTasksAbortRef = useRef<AbortController | null>(null);
  const activeTasksCountRef = useRef(0);
  activeTasksCountRef.current = activeTasks.length;
  const [online, setOnline] = useState(() => navigator.onLine !== false);
  const onlineRef = useRef(online);
  onlineRef.current = online;
  const prevOnlineRef = useRef(online);
  const [theme, setThemeState] = useState<"light" | "dark">(() =>
    document.documentElement.dataset.theme === "dark" ? "dark" : "light"
  );
  const [lang, setLangState] = useState<Lang>(() => getLang());

  const checkGroupPermission = useCallback(async (groupId: string) => {
    if (!groupId) {
      setCanManageGroup(false);
      return false;
    }
    try {
      await api(`/v1/groups/${encodeURIComponent(groupId)}/policy`);
      setCanManageGroup(true);
      return true;
    } catch {
      setCanManageGroup(false);
      return false;
    }
  }, []);

  const refreshSystem = useCallback(async () => {
    try {
      const info = await api<SystemInfo>("/v1/system/info");
      setSystemInfo(info);
    } catch {
      setSystemInfo(null);
    }
  }, []);

  const refreshActiveTasks = useCallback(async () => {
    if (stage !== "ready" || !account || !onlineRef.current) return;
    if (isIsolatedPublicLocation()) return;

    activeTasksAbortRef.current?.abort();
    const ctrl = new AbortController();
    activeTasksAbortRef.current = ctrl;
    const seq = ++activeTasksSeqRef.current;

    try {
      const qs = new URLSearchParams({ limit: "20" });
      if (activeGroup) qs.set("group_id", activeGroup);
      const res = await api<TaskListResponse>(`/v1/tasks?${qs.toString()}`, {
        signal: ctrl.signal,
      });
      if (ctrl.signal.aborted || seq !== activeTasksSeqRef.current) return;
      const list = Array.isArray(res?.tasks) ? res.tasks : [];
      setActiveTasks(list.filter((item) => ACTIVE_TASK_STATES.has(item.state)));
    } catch {
      // Ignore abort & transient network errors; retain last known state until next check
    } finally {
      if (activeTasksAbortRef.current === ctrl) {
        activeTasksAbortRef.current = null;
      }
    }
  }, [stage, account, activeGroup]);

  // loadGroups refreshes the group list and resolves the group of the
  // current URL. It reports the active group and whether the actor manages it.
  const loadGroups = useCallback(async (): Promise<{
    active: string;
    manage: boolean;
  }> => {
    try {
      const list = (await api<Group[]>("/v1/groups")) || [];
      setGroups(list);
      const cur = new URL(window.location.href).searchParams.get("group_id") || "";
      if (cur && list.some((g) => g.id === cur)) {
        setActiveGroupState(cur);
        return { active: cur, manage: await checkGroupPermission(cur) };
      }
      setActiveGroupState("");
      setCanManageGroup(false);
    } catch {
      setGroups([]);
      setCanManageGroup(false);
    }
    return { active: "", manage: false };
  }, [checkGroupPermission]);

  const refreshGroups = useCallback(async () => {
    await loadGroups();
  }, [loadGroups]);

  const refreshAccount = useCallback(async () => {
    const me = await api<AuthMeResponse>("/v1/auth/me");
    setAccount(me.account);
    setAuthSource(me.source || "");
    setApiSession(me.csrf_token || "", true);
  }, []);

  const enterWorkspace = useCallback(
    async (startParam = "", miniCsrf = "") => {
      const me = await api<AuthMeResponse>("/v1/auth/me");
      if (isMiniApp() && (me.source !== "telegram" || me.csrf_token !== miniCsrf)) {
        throw new Error(t("Telegram 会话未建立，请从机器人重新打开。"));
      }
      setAccount(me.account);
      setAuthSource(me.source || "");
      setApiSession(me.csrf_token || "", true);
      const isInviteStart = startParam.startsWith("invite_");
      // group_<id> opens that group's space management page (sent by the
      // bot when the group has backends allocated but none enabled).
      const groupStart = startParam.startsWith("group_")
        ? startParam.slice(6).trim()
        : "";
      if (groupStart) {
        const groupUrl = new URL(window.location.href);
        groupUrl.searchParams.set("group_id", groupStart);
        window.history.replaceState(null, "", groupUrl);
      }
      let resolved = { active: "", manage: false };
      if (!isInviteStart) {
        [resolved] = await Promise.all([loadGroups(), refreshSystem()]);
      }

      if (startParam) {
        const nextUrl = new URL(window.location.href);
        nextUrl.searchParams.delete("invite");
        nextUrl.searchParams.delete("report");
        nextUrl.searchParams.delete("draft");
        nextUrl.searchParams.delete("rule");
        if (isInviteStart) {
          const inviteId = startParam.slice(7);
          nextUrl.searchParams.delete("group_id");
          nextUrl.hash = `#invite/${encodeURIComponent(inviteId)}`;
          window.history.replaceState(null, "", nextUrl);
          window.dispatchEvent(new HashChangeEvent("hashchange"));
        } else if (startParam.startsWith("launch_")) {
          const launch = await api<{
            group_id?: string;
            continuation_id?: string;
            draft_id?: string;
          }>(`/v1/telegram/launch/${encodeURIComponent(startParam.slice(7))}`);
          if (launch.group_id) {
            nextUrl.searchParams.set("group_id", launch.group_id);
            setActiveGroupState(launch.group_id);
            await checkGroupPermission(launch.group_id);
          } else {
            nextUrl.searchParams.delete("group_id");
            setActiveGroupState("");
            setCanManageGroup(false);
          }
          setContinuationId(launch.continuation_id || "");
          nextUrl.hash = launch.draft_id
            ? `#draft/${encodeURIComponent(launch.draft_id)}`
            : "#home";
          window.history.replaceState(null, "", nextUrl);
          window.dispatchEvent(new HashChangeEvent("hashchange"));
        } else if (groupStart) {
          // Not a member: stay in the personal space. A member who may not
          // manage the group lands on its workbench.
          if (resolved.active === groupStart) {
            nextUrl.hash = resolved.manage ? "#admin" : "#home";
          } else {
            nextUrl.searchParams.delete("group_id");
            nextUrl.hash = "#home";
          }
          window.history.replaceState(null, "", nextUrl);
          window.dispatchEvent(new HashChangeEvent("hashchange"));
        } else if (startParam.startsWith("draft_")) {
          nextUrl.hash = `#draft/${encodeURIComponent(startParam)}`;
          window.history.replaceState(null, "", nextUrl);
          window.dispatchEvent(new HashChangeEvent("hashchange"));
        } else if (startParam.startsWith("task_")) {
          nextUrl.hash = `#task/${encodeURIComponent(startParam)}`;
          window.history.replaceState(null, "", nextUrl);
          window.dispatchEvent(new HashChangeEvent("hashchange"));
        }
      }
      setLoginHint("");
      setStage("ready");
    },
    [checkGroupPermission, loadGroups, refreshSystem]
  );

  const setActiveGroup = useCallback(
    async (groupId: string) => {
      const url = new URL(window.location.href);
      if (groupId) url.searchParams.set("group_id", groupId);
      else url.searchParams.delete("group_id");
      url.searchParams.delete("report");
      url.searchParams.delete("draft");
      url.searchParams.delete("rule");
      url.hash = "#home";
      window.history.replaceState(null, "", url);
      activeTasksAbortRef.current?.abort();
      activeTasksAbortRef.current = null;
      activeTasksSeqRef.current += 1;
      setActiveTasks([]);
      setActiveGroupState(groupId);
      setContinuationId("");
      await checkGroupPermission(groupId);
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    },
    [checkGroupPermission]
  );

  const clearContinuation = useCallback(() => {
    setContinuationId("");
  }, []);

  const openLaunchInWorkspace = useCallback(
    async (launchId: string) => {
      const cleanId = launchId.trim();
      if (!cleanId) {
        throw new Error(t("入口不可用"));
      }
      const launch = await api<{
        group_id?: string;
        continuation_id?: string;
        draft_id?: string;
      }>(`/v1/telegram/launch/${encodeURIComponent(cleanId)}`);

      await Promise.all([refreshGroups(), refreshSystem()]);

      const nextUrl = new URL(window.location.href);
      nextUrl.searchParams.delete("invite");
      nextUrl.searchParams.delete("report");
      nextUrl.searchParams.delete("draft");
      nextUrl.searchParams.delete("rule");
      if (launch.group_id) {
        nextUrl.searchParams.set("group_id", launch.group_id);
        setActiveGroupState(launch.group_id);
        await checkGroupPermission(launch.group_id);
      } else {
        nextUrl.searchParams.delete("group_id");
        setActiveGroupState("");
        setCanManageGroup(false);
      }
      setContinuationId(launch.continuation_id || "");
      nextUrl.hash = launch.draft_id
        ? `#draft/${encodeURIComponent(launch.draft_id)}`
        : "#home";
      window.history.replaceState(null, "", nextUrl);
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    },
    [checkGroupPermission, refreshGroups, refreshSystem]
  );

  const logout = useCallback(async () => {
    try {
      await apiPost("/v1/auth/logout");
    } catch {
      // ignore 401
    }
    setApiSession("", false);
    setAccount(null);
    setGroups([]);
    setActiveGroupState("");
    setContinuationId("");
    setCanManageGroup(false);
    setSystemInfo(null);
    activeTasksAbortRef.current?.abort();
    activeTasksAbortRef.current = null;
    activeTasksSeqRef.current += 1;
    setActiveTasks([]);
    window.history.replaceState(null, "", window.location.pathname);
    const tg = getTelegramBridge();
    if (isMiniApp() && tg) {
      setMiniError(t("已退出。请从机器人重新打开工作台。"));
      setStage("mini-error");
      tg.close?.();
      return;
    }
    setStage("login");
  }, []);

  const toggleTheme = useCallback(() => {
    haptic("light");
    setThemeState((prev) => {
      const next = prev === "dark" ? "light" : "dark";
      try {
        localStorage.setItem("tide-theme", next);
      } catch {
        // ignore
      }
      paintThemeSurface(next);
      return next;
    });
  }, []);

  const toggleLang = useCallback(() => {
    haptic("light");
    const next: Lang = lang === "en" ? "zh" : "en";
    setLang(next);
    setLangState(next);
  }, [lang]);

  useEffect(() => {
    paintThemeSurface(theme);
  }, [theme]);

  // Global active task awareness: abort and reset on space switch, refresh on
  // boot/space-switch, explicit task change events, visibility, entering #task/,
  // or while active tasks exist. Never race HistoryPage's initial /v1/tasks fetch
  // on boot/hashchange or fire on isolated #share / #invite views.
  useEffect(() => {
    activeTasksAbortRef.current?.abort();
    activeTasksAbortRef.current = null;
    activeTasksSeqRef.current += 1;
    setActiveTasks([]);

    if (stage !== "ready" || !account) {
      return;
    }

    if (!isHistoryLocation() && !isIsolatedPublicLocation()) {
      void refreshActiveTasks();
    }

    const onTasksChanged = () => {
      if (!isIsolatedPublicLocation()) {
        void refreshActiveTasks();
      }
    };
    const onHashChange = () => {
      if (isHistoryLocation() || isIsolatedPublicLocation()) return;
      if (isTaskDetailLocation() || activeTasksCountRef.current > 0) {
        void refreshActiveTasks();
      }
    };
    const onVisibility = () => {
      if (
        document.visibilityState === "visible" &&
        !isIsolatedPublicLocation() &&
        (!isHistoryLocation() || activeTasksCountRef.current > 0)
      ) {
        void refreshActiveTasks();
      }
    };
    window.addEventListener("shione-tasks-changed", onTasksChanged);
    window.addEventListener("hashchange", onHashChange);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      activeTasksAbortRef.current?.abort();
      activeTasksAbortRef.current = null;
      activeTasksSeqRef.current += 1;
      window.removeEventListener("shione-tasks-changed", onTasksChanged);
      window.removeEventListener("hashchange", onHashChange);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [stage, account, activeGroup, refreshActiveTasks]);

  // Refresh once when connectivity recovers from offline -> online
  useEffect(() => {
    const wasOnline = prevOnlineRef.current;
    prevOnlineRef.current = online;
    if (
      !wasOnline &&
      online &&
      stage === "ready" &&
      account &&
      !isIsolatedPublicLocation() &&
      (!isHistoryLocation() || activeTasksCountRef.current > 0)
    ) {
      void refreshActiveTasks();
    }
  }, [online, stage, account, refreshActiveTasks]);

  useEffect(() => {
    if (stage !== "ready" || !account || !online || activeTasks.length === 0) {
      return;
    }
    const timer = window.setInterval(() => {
      if (
        document.visibilityState === "visible" &&
        !isIsolatedPublicLocation()
      ) {
        void refreshActiveTasks();
      }
    }, 5000);
    return () => window.clearInterval(timer);
  }, [stage, account, online, activeTasks.length, refreshActiveTasks]);

  useEffect(() => {
    const onOnline = () => setOnline(true);
    const onOffline = () => setOnline(false);
    const onExpired = () => {
      setApiSession("", false);
      setAccount(null);
      if (isMiniApp()) {
        setMiniError(t("会话已失效，请从机器人重新进入。"));
        setStage("mini-error");
      } else {
        setLoginHint(t("会话已失效，请重新登录。登录后将回到刚才的页面。"));
        setStage("login");
      }
    };
    window.addEventListener("online", onOnline);
    window.addEventListener("offline", onOffline);
    window.addEventListener("tide-expired", onExpired);
    return () => {
      window.removeEventListener("online", onOnline);
      window.removeEventListener("offline", onOffline);
      window.removeEventListener("tide-expired", onExpired);
    };
  }, []);

  useEffect(() => {
    const media = window.matchMedia?.("(prefers-color-scheme: dark)");
    if (!media) return;
    const onChange = (e: MediaQueryListEvent) => {
      try {
        if (localStorage.getItem("tide-theme")) return;
      } catch {
        // ignore
      }
      if (!isMiniApp()) {
        const next = e.matches ? "dark" : "light";
        setThemeState(next);
        paintThemeSurface(next);
      }
    };
    media.addEventListener?.("change", onChange);
    return () => media.removeEventListener?.("change", onChange);
  }, []);

  // Boot sequence
  useEffect(() => {
    let cancelled = false;
    (async () => {
      if (isMiniApp()) {
        try {
          const bridge = getTelegramBridge();
          if (!bridge?.initData) {
            throw new Error(t("请从 Telegram 机器人重新打开此入口。"));
          }
          const auth = await apiPost<{ csrf_token: string; start_param: string }>(
            "/v1/auth/mini-app",
            {
              init_data: bridge.initData,
              framed: window.top !== window.self,
            }
          );
          if (window.location.hash.includes("tgWebApp")) {
            window.history.replaceState(
              null,
              "",
              window.location.pathname + window.location.search
            );
          }
          bridge.ready?.();
          bridge.expand?.();
          bridge.disableVerticalSwipes?.();
          bridge.onEvent?.("themeChanged", () => {
            try {
              if (localStorage.getItem("tide-theme")) return;
            } catch {
              // ignore
            }
            const next = bridge.colorScheme === "dark" ? "dark" : "light";
            setThemeState(next);
            paintThemeSurface(next);
          });
          if (!cancelled) {
            await enterWorkspace(auth.start_param || "", auth.csrf_token);
          }
        } catch (err) {
          if (!cancelled) {
            setMiniError(
              err instanceof Error ? err.message : t("Telegram 会话未建立，请从机器人重新打开。")
            );
            setStage("mini-error");
          }
        }
        return;
      }

      try {
        await enterWorkspace();
      } catch (err) {
        if (cancelled) return;
        if (err instanceof ApiError && err.status === 401) {
          try {
            const st = await api<SetupStatus>("/v1/setup/status");
            if (!cancelled && st.needs_setup) {
              setSetupInfo(st);
              setStage("setup");
              return;
            }
          } catch {
            // fallback to login
          }
        }
        setStage("login");
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [enterWorkspace]);

  return (
    <AppContext.Provider
      value={{
        stage,
        setupInfo,
        loginHint,
        miniError,
        account,
        authSource,
        groups,
        activeGroup,
        continuationId,
        canManageGroup,
        systemInfo,
        activeTasks,
        theme,
        lang,
        online,
        setActiveGroup,
        clearContinuation,
        openLaunchInWorkspace,
        toggleTheme,
        toggleLang,
        enterWorkspace,
        logout,
        refreshSystem,
        refreshGroups,
        refreshAccount,
        refreshActiveTasks,
      }}
    >
      {children}
    </AppContext.Provider>
  );
}
