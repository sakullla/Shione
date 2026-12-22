import React, { Suspense, useEffect, useMemo, useState } from "react";
import { Loader2 } from "lucide-react";
import { t } from "@/i18n";
import { AppProvider, useApp } from "@/context/AppContext";
import { ToastProvider } from "@/context/ToastContext";
import { navigateTo, parseLocation, type ParsedRoute } from "@/lib/router";
import { Shell } from "@/components/Shell";
import { ErrorBoundary } from "@/components/ErrorBoundary";
import { Skeleton } from "@/components/ui";
import { LoginPage } from "@/pages/LoginPage";
import { SetupPage } from "@/pages/SetupPage";
import { WorkbenchPage } from "@/pages/WorkbenchPage";
import { SubscriptionsPage } from "@/pages/SubscriptionsPage";
import { SchedulesPage } from "@/pages/SchedulesPage";
import { HistoryPage, type HistoryBookmark } from "@/pages/HistoryPage";
import { TaskDetailPage } from "@/pages/TaskDetailPage";
import { ComparePage } from "@/pages/ComparePage";
import { SharePage } from "@/pages/SharePage";
import { AccountPage } from "@/pages/AccountPage";
import { InvitePage } from "@/pages/InvitePage";

const AdminPage = React.lazy(() =>
  import("@/pages/admin/AdminPage").then((m) => ({ default: m.AdminPage }))
);

function WorkspaceRouter() {
  const { stage, setupInfo, miniError, activeGroup, account } = useApp();
  // Lifetime is limited to this signed-in workspace. Never write searches to storage.
  const historyBookmark = useMemo<{ current: HistoryBookmark | null }>(
    () => ({ current: null }), [stage, activeGroup, account?.id]
  );
  const [route, setRoute] = useState<ParsedRoute>(() => parseLocation());
  const [allowInviteLogin, setAllowInviteLogin] = useState(false);

  useEffect(() => {
    const sync = () => setRoute(parseLocation());
    window.addEventListener("hashchange", sync);
    window.addEventListener("popstate", sync);
    return () => {
      window.removeEventListener("hashchange", sync);
      window.removeEventListener("popstate", sync);
    };
  }, []);

  useEffect(() => {
    if (stage !== "login" || route.rawPage !== "invite") {
      setAllowInviteLogin(false);
    }
  }, [stage, route.rawPage, route.id]);

  if (route.rawPage === "share") {
    return (
      <ErrorBoundary
        resetKey={`share/${route.shareToken || route.id}`}
        onHome={() => navigateTo("home")}
      >
        <SharePage key={route.shareToken || route.id} token={route.shareToken || route.id} />
      </ErrorBoundary>
    );
  }

  if (stage === "loading") {
    return (
      <div className="flex min-h-screen items-center justify-center bg-[var(--bg)] p-6 text-sm text-[var(--muted)]">
        <div className="flex flex-col items-center gap-3 text-center">
          <img
            src="/assets/mark.svg"
            alt=""
            width={40}
            height={40}
            className="h-10 w-10 rounded-xl"
          />
          <div className="flex items-center gap-2 text-xs font-medium text-[var(--muted)]">
            <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--brand)]" />
            <span>
              {route.rawPage === "invite"
                ? t("正在验证受邀身份…")
                : t("正在打开汐音工作台…")}
            </span>
          </div>
        </div>
      </div>
    );
  }

  if (stage === "mini-error") {
    return (
      <div className="flex min-h-screen items-center justify-center bg-[var(--bg)] p-6">
        <div className="card-surface max-w-md rounded-xl p-6 text-center text-sm">
          <p className="text-[var(--ink)]">{miniError}</p>
          <a
            href="/"
            target="_blank"
            rel="noopener noreferrer"
            className="mt-4 inline-block text-xs font-medium text-[var(--brand-ink)] hover:underline"
          >
            {t("在浏览器使用独立账号")}
          </a>
        </div>
      </div>
    );
  }

  if (stage === "setup" && setupInfo) {
    return <SetupPage info={setupInfo} />;
  }

  if (stage === "login") {
    if (route.rawPage === "invite" && !allowInviteLogin) {
      return (
        <InvitePage
          inviteId={route.id}
          unauthenticated
          onRequestLogin={() => setAllowInviteLogin(true)}
        />
      );
    }
    return <LoginPage />;
  }

  // Any route change clears a caught render error.
  const routeKey = `${window.location.search}|${route.rawPage}/${route.id}/${route.adminModule}/${route.adminSub}/${route.bookmarkKey || ""}/${route.historyTab || ""}/${route.subscriptionId || ""}`;
  const goHome = () => navigateTo("home");

  if (route.rawPage === "invite") {
    return (
      <ErrorBoundary resetKey={routeKey} onHome={goHome}>
        <InvitePage key={route.id} inviteId={route.id} />
      </ErrorBoundary>
    );
  }

  return (
    <Shell route={route}>
      <ErrorBoundary resetKey={routeKey} onHome={goHome}>
        {route.page === "test" && (
          <WorkbenchPage
            draftKey={route.bookmarkKind === "draft" ? route.bookmarkKey : undefined}
            ruleKey={route.bookmarkKind === "rule" ? route.bookmarkKey : undefined}
            subscriptionId={route.subscriptionId}
          />
        )}
        {route.page === "subscriptions" && (
          <SubscriptionsPage initialSubscriptionId={route.subscriptionId} />
        )}
        {route.page === "schedules" && (
          <SchedulesPage initialSubscriptionId={route.subscriptionId} />
        )}
        {route.page === "history" &&
          (route.rawPage === "compare" ? (
            <ComparePage
              taskAId={route.compareA || ""}
              taskBId={route.compareB || ""}
            />
          ) : route.rawPage === "task" && route.id ? (
            <TaskDetailPage key={route.id} taskKey={route.id} />
          ) : (
            <HistoryPage
              key={activeGroup}
              bookmark={historyBookmark}
              initialTab={route.historyTab === "trends" ? "trends" : undefined}
              initialSubscriptionId={route.subscriptionId}
            />
          ))}
        {route.page === "account" && (
          <AccountPage initialTab={route.accountTab || "profile"} />
        )}
        {route.page === "admin" && (
          <Suspense fallback={<Skeleton kind="form" />}>
            <AdminPage module={route.adminModule} sub={route.adminSub} />
          </Suspense>
        )}
      </ErrorBoundary>
    </Shell>
  );
}

export function App() {
  return (
    <ToastProvider>
      <AppProvider>
        <WorkspaceRouter />
      </AppProvider>
    </ToastProvider>
  );
}
