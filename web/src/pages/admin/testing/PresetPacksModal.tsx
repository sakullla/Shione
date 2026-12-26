import React, { useMemo, useState } from "react";
import { Check, ChevronDown, ChevronUp, Loader2 } from "lucide-react";
import { t } from "@/i18n";
import { Badge, Modal, SearchInput } from "@/components/ui";
import type { ProbePresetPack } from "@/types/api";

export function PresetPacksModal({
  open,
  onClose,
  packs,
  existingProbeIds,
  applyingPack,
  onApplyPack,
}: {
  open: boolean;
  onClose: () => void;
  packs: ProbePresetPack[];
  existingProbeIds: Set<string>;
  applyingPack: string;
  onApplyPack: (packId: string) => void;
}) {
  const [search, setSearch] = useState("");
  const [expandedPack, setExpandedPack] = useState<string>("");

  const filteredPacks = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return packs;
    return packs.filter((pack) => {
      const hay = [
        pack.name,
        pack.name_en,
        pack.id,
        pack.region,
        pack.description,
        ...pack.probes.map((p) => `${p.name} ${p.name_en || ""} ${p.id}`),
      ]
        .filter(Boolean)
        .join(" ")
        .toLowerCase();
      return hay.includes(q);
    });
  }, [packs, search]);

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t("分区域流媒体与 AI 解锁预设库")}
      subtitle={t("按区域按需一键导入，已存在的规则 ID 将自动跳过不覆盖。")}
      size="xl"
      footer={
        <>
          <button
            type="button"
            disabled={applyingPack === "all"}
            onClick={() => onApplyPack("all")}
            className="btn-secondary mr-auto inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-medium"
          >
            {applyingPack === "all" && (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            )}
            {t("一键导入全部预设")}
          </button>
          <button
            type="button"
            onClick={onClose}
            className="btn-primary rounded-lg px-4 py-2 text-xs font-semibold"
          >
            {t("关闭")}
          </button>
        </>
      }
    >
      <div className="space-y-4">
        <SearchInput
          value={search}
          onChange={setSearch}
          size="sm"
          placeholder={t("搜索分区、平台或规则 ID（如 Netflix / AI / JP）…")}
        />

        {filteredPacks.length === 0 ? (
          <div className="py-8 text-center text-xs text-[var(--muted)]">
            {t("未找到匹配的区域预设包。")}
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {filteredPacks.map((pack) => {
              const total = pack.probes.length;
              const importedCount = pack.probes.filter((p) =>
                existingProbeIds.has(p.id)
              ).length;
              const allImported = total > 0 && importedCount === total;
              const isExpanded = expandedPack === pack.id;

              const isRecommended = Boolean(
                pack.recommended || pack.id === "featured_unlock"
              );

              return (
                <div
                  key={pack.id}
                  className={`flex flex-col justify-between rounded-lg p-4 transition-colors ${
                    isRecommended
                      ? "bg-[var(--brand-soft)]/35"
                      : "bg-[var(--surface-2)]/40"
                  }`}
                >
                  <div>
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1">
                          <span className="text-sm font-semibold text-[var(--ink)]">
                            {pack.name}
                          </span>
                          {isRecommended && (
                            <Badge tone="brand">{t("默认推荐")}</Badge>
                          )}
                          {pack.region && !isRecommended && (
                            <span className="text-[11px] text-[var(--muted)]">
                              · {pack.region}
                            </span>
                          )}
                        </div>
                      </div>
                      <span
                        className={`inline-flex shrink-0 items-center gap-1 text-[11px] font-medium tabular-nums ${
                          allImported
                            ? "text-[var(--ok)]"
                            : importedCount > 0
                              ? "text-[var(--brand-ink)]"
                              : "text-[var(--muted)]"
                        }`}
                      >
                        {allImported ? (
                          <>
                            <Check className="h-3 w-3" />
                            {t("已全导入")}
                          </>
                        ) : importedCount > 0 ? (
                          `${importedCount}/${total}`
                        ) : (
                          total
                        )}
                      </span>
                    </div>

                    {pack.description && (
                      <p className="mt-1.5 text-xs leading-relaxed text-[var(--muted)]">
                        {pack.description}
                      </p>
                    )}

                    {/* Expandable Probe List Preview (hairline-divided, no nested box) */}
                    <div className="mt-2.5">
                      <button
                        type="button"
                        onClick={() =>
                          setExpandedPack((cur) =>
                            cur === pack.id ? "" : pack.id
                          )
                        }
                        className="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--brand-ink)] hover:underline"
                      >
                        {isExpanded
                          ? t("收起内含规则")
                          : t("预览 {0} 条探测规则", total)}
                        {isExpanded ? (
                          <ChevronUp className="h-3 w-3" />
                        ) : (
                          <ChevronDown className="h-3 w-3" />
                        )}
                      </button>

                      {isExpanded && (
                        <ul className="mt-2 max-h-36 space-y-1 overflow-y-auto border-t border-[var(--line)] pt-2 text-[11px]">
                          {pack.probes.map((probe) => {
                            const exists = existingProbeIds.has(probe.id);
                            return (
                              <li
                                key={probe.id}
                                className="flex items-center justify-between gap-2"
                              >
                                <div className="min-w-0 truncate">
                                  <span className="font-medium text-[var(--ink)]">
                                    {probe.name}
                                  </span>{" "}
                                  <span className="font-mono text-[10px] text-[var(--muted)]">
                                    {probe.id}
                                  </span>
                                </div>
                                {exists && (
                                  <span className="shrink-0 text-[10px] font-medium text-[var(--ok)]">
                                    {t("已存在")}
                                  </span>
                                )}
                              </li>
                            );
                          })}
                        </ul>
                      )}
                    </div>
                  </div>

                  <button
                    type="button"
                    disabled={applyingPack === pack.id || allImported}
                    onClick={() => onApplyPack(pack.id)}
                    className={`mt-3.5 inline-flex w-full items-center justify-center gap-1.5 rounded-lg py-2 text-xs font-medium ${
                      allImported
                        ? "bg-[var(--surface)]/60 text-[var(--muted)] cursor-default"
                        : "btn-secondary"
                    }`}
                  >
                    {applyingPack === pack.id && (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    )}
                    {allImported
                      ? t("全部规则已导入")
                      : applyingPack === pack.id
                        ? t("导入中…")
                        : t("导入此分区")}
                  </button>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </Modal>
  );
}
