import React from "react";
import { FileText, Shield, Sliders, Users } from "lucide-react";
import { t } from "@/i18n";
import { SegmentedControl } from "@/components/ui";
import { AdminAccountsTab } from "./members/AdminAccountsTab";
import { AdminGroupsTab } from "./members/AdminGroupsTab";
import { AdminReportRetentionTab } from "./members/AdminReportRetentionTab";
import { AdminAuditTab } from "./members/AdminAuditTab";
import type { AdminBackendDetail, SystemSettingsView } from "@/types/api";

type MembersSection = "accounts" | "groups" | "report" | "audit";

export function AdminMembers({
  subTab,
  settings,
  backends,
  onReload,
  onSubTabChange,
}: {
  subTab: string;
  settings: SystemSettingsView;
  backends: AdminBackendDetail[];
  onReload: () => Promise<void>;
  onSubTabChange: (sub: string) => void;
}) {
  const activeTab: MembersSection =
    subTab === "groups"
      ? "groups"
      : subTab === "report" || subTab === "retention"
        ? "report"
        : subTab === "audit"
          ? "audit"
          : "accounts";

  return (
    <div className="space-y-5">
      <div className="max-w-full overflow-x-auto pb-0.5">
        <SegmentedControl<MembersSection>
          ariaLabel={t("成员与系统分区")}
          value={activeTab}
          onChange={onSubTabChange}
          options={[
            {
              value: "accounts",
              label: t("用户与权限"),
              icon: <Users className="h-3.5 w-3.5" />,
            },
            {
              value: "groups",
              label: t("群组管理"),
              icon: <Sliders className="h-3.5 w-3.5" />,
            },
            {
              value: "report",
              label: t("报告与留存"),
              icon: <Shield className="h-3.5 w-3.5" />,
            },
            {
              value: "audit",
              label: t("审计日志"),
              icon: <FileText className="h-3.5 w-3.5" />,
            },
          ]}
        />
      </div>

      {activeTab === "accounts" && <AdminAccountsTab />}
      {activeTab === "groups" && <AdminGroupsTab backends={backends} />}
      {activeTab === "report" && (
        <AdminReportRetentionTab
          settings={settings}
          onReload={onReload}
          focusRetention={subTab === "retention"}
        />
      )}
      {activeTab === "audit" && <AdminAuditTab />}
    </div>
  );
}
