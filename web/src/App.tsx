import React, { Suspense, useEffect, useState } from "react";
import { Loader2 } from "lucide-react";
import { t } from "@/i18n";
import { AppProvider, useApp } from "@/context/AppContext";
import { ToastProvider } from "@/context/ToastContext";
import { parseLocation, type ParsedRoute } from "@/lib/router";
import { Shell } from "@/components/Shell";
import { Skeleton } from "@/components/ui";
import { LoginPage } from "@/pages/LoginPage";
import { SetupPage } from "@/pages/SetupPage";
import { WorkbenchPage } from "@/pages/WorkbenchPage";
import { HistoryPage } from "@/pages/HistoryPage";
import { TaskDetailPage } from "@/pages/TaskDetailPage";
import { AccountPage } from "@/pages/AccountPage";
import { InvitePage } from "@/pages/InvitePage";

const AdminPage = React.lazy(() =>
  import("@/pages/admin/AdminPage").then((m) => ({ default: m.AdminPage }))
);

function WorkspaceRouter() {
  const { stage, setupInfo, miniError } = useApp();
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

  if (stage === "loading") {
    return (
      <div className="flex min-h-screen items-center justify-center bg-[var(--bg)] text-sm text-[var(--muted)]">
        <div className="flex items-center gap-2.5">
          <Loader2 className="h-4 w-4 animate-spin text-[var(--brand)]" />
          <span>
            {route.rawPage === "invite"
              ? t("正在验证受邀身份…")
              : t("正在打开汐音工作台…")}
          </span>
        </div>
      </div>
    );
  }

  if (stage === "mini-error") {
    return (
      <div className="flex min-h-screen items-center justify-center bg-[var(--bg)] p-6">
        <div className="card-surface max-w-md rounded-2xl p-6 text-center text-sm">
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

  if (route.rawPage === "invite") {
    return <InvitePage inviteId={route.id} />;
  }

  return (
    <Shell route={route}>
      {route.page === "test" && (
        <WorkbenchPage
          draftKey={route.bookmarkKind === "draft" ? route.bookmarkKey : undefined}
          ruleKey={route.bookmarkKind === "rule" ? route.bookmarkKey : undefined}
        />
      )}
      {route.page === "history" &&
        (route.rawPage === "task" && route.id ? (
          <TaskDetailPage taskKey={route.id} />
        ) : (
          <HistoryPage />
        ))}
      {route.page === "account" && (
        <AccountPage initialTab={route.accountTab || "profile"} />
      )}
      {route.page === "admin" && (
        <Suspense fallback={<Skeleton kind="form" />}>
          <AdminPage module={route.adminModule} sub={route.adminSub} />
        </Suspense>
      )}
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
