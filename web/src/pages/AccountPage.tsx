import React, { useCallback, useEffect, useState } from "react";
import { BarChart3, Bookmark, User, Users } from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api } from "@/lib/api";
import { navigateTo } from "@/lib/router";
import { Badge, PageHeader, SegmentedControl, Skeleton } from "@/components/ui";
import { AccountProfileTab } from "@/components/account/AccountProfileTab";
import { AccountUsageTab } from "@/components/account/AccountUsageTab";
import { AccountDefaultsEditor } from "@/components/account/AccountDefaultsEditor";
import { AccountPresetsSection } from "@/components/account/AccountPresetsSection";
import type { AccountTab } from "@/components/account/accountHelpers";
import type { CatalogView, Rule, UsageView } from "@/types/api";

export function AccountPage({
  initialTab = "profile",
}: {
  initialTab?: AccountTab;
}) {
  const { groups, activeGroup, canManageGroup } = useApp();
  const { toast } = useToast();
  const activeGroupName = activeGroup
    ? groups.find((g) => g.id === activeGroup)?.name || activeGroup
    : "";

  const [tab, setTab] = useState<AccountTab>(initialTab);
  useEffect(() => {
    setTab(initialTab);
  }, [initialTab]);

  function selectTab(next: AccountTab) {
    setTab(next);
    navigateTo(next === "profile" ? "account" : `account/${next}`);
  }

  // Usage state
  const [usage, setUsage] = useState<UsageView | null>(null);
  const [usageLoading, setUsageLoading] = useState(false);

  // Space Defaults & Saved Presets state
  const [catalog, setCatalog] = useState<CatalogView | null>(null);
  const [rules, setRules] = useState<Rule[]>([]);
  const [rulesLoading, setRulesLoading] = useState(false);
  const [catalogError, setCatalogError] = useState("");

  const canEditRules = !activeGroup || canManageGroup;

  const loadUsage = useCallback(async () => {
    setUsageLoading(true);
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const res = await api<UsageView>(`/v1/usage${qs}`);
      setUsage(res);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("加载资源用量失败"), "error");
    } finally {
      setUsageLoading(false);
    }
  }, [activeGroup, toast]);

  const loadDefaultsAndRules = useCallback(async () => {
    setRulesLoading(true);
    setCatalogError("");
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const cat = await api<CatalogView>(`/v1/catalog${qs}`);
      setCatalog(cat);
      setRules(cat.rules || []);
    } catch (e) {
      // Fallback to /v1/rules when catalog is unavailable (e.g. unauthorized personal user).
      setCatalog(null);
      setCatalogError(
        e instanceof Error ? e.message : t("无法加载个人默认配置目录")
      );
      try {
        const qs = activeGroup
          ? `?group_id=${encodeURIComponent(activeGroup)}`
          : "";
        const res = await api<{ rules: Rule[] }>(`/v1/rules${qs}`);
        setRules(res.rules || []);
      } catch (rErr) {
        setRules([]);
        toast(
          rErr instanceof Error ? rErr.message : t("加载常用预设失败"),
          "error"
        );
      }
    } finally {
      setRulesLoading(false);
    }
  }, [activeGroup, toast]);

  useEffect(() => {
    if (tab === "usage") loadUsage();
    if (tab === "rules") loadDefaultsAndRules();
  }, [tab, loadUsage, loadDefaultsAndRules]);

  return (
    <div className="space-y-5 sm:space-y-6">
      <PageHeader
        title={t("账号")}
        subtitle={t(
          "管理个人资料、Telegram 绑定、资源用量、默认配置与常用预设。"
        )}
        actions={
          <Badge tone={activeGroup ? "brand" : "neutral"}>
            {activeGroup ? (
              <>
                <Users className="h-3 w-3" />
                {activeGroupName}
              </>
            ) : (
              <>
                <User className="h-3 w-3" />
                {t("个人空间")}
              </>
            )}
          </Badge>
        }
      />

      <div className="max-w-full overflow-x-auto pb-0.5">
        <SegmentedControl<AccountTab>
          ariaLabel={t("账号设置分区")}
          value={tab}
          onChange={selectTab}
          options={[
            {
              value: "profile",
              label: t("资料与绑定"),
              icon: <User className="h-3.5 w-3.5" />,
            },
            {
              value: "usage",
              label: t("资源用量"),
              icon: <BarChart3 className="h-3.5 w-3.5" />,
            },
            {
              value: "rules",
              label: t("默认配置与常用预设"),
              icon: <Bookmark className="h-3.5 w-3.5" />,
              badge:
                tab === "rules" && rules.length > 0 ? rules.length : undefined,
            },
          ]}
        />
      </div>

      {tab === "profile" && <AccountProfileTab />}

      {tab === "usage" && (
        <AccountUsageTab
          usage={usage}
          loading={usageLoading}
          onReload={loadUsage}
        />
      )}

      {tab === "rules" &&
        (rulesLoading ? (
          <Skeleton kind="report" />
        ) : (
          <div className="space-y-5">
            <AccountDefaultsEditor
              activeGroup={activeGroup}
              canManageGroup={canManageGroup}
              catalog={catalog}
              catalogError={catalogError}
              onReload={loadDefaultsAndRules}
            />
            <AccountPresetsSection
              activeGroup={activeGroup}
              canEditRules={canEditRules}
              catalog={catalog}
              rules={rules}
              setRules={setRules}
              onReload={loadDefaultsAndRules}
            />
          </div>
        ))}
    </div>
  );
}
