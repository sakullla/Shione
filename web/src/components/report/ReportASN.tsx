import React, { useEffect, useState } from "react";
import { api } from "@/lib/api";
import { t } from "@/i18n";

interface BGP {
  asn: number;
  holder?: string;
  announced?: boolean;
  ipv4_prefixes?: number;
  ipv6_prefixes?: number;
  neighbours?: number;
  partial: boolean;
  observed_at?: string;
}

// Only the authenticated task view supplies a scope. Shared reports are static.
export function ReportASN({ asn, group }: { asn: number; group?: string }) {
  const [open, setOpen] = useState(false);
  const [result, setResult] = useState<BGP>();
  const [error, setError] = useState("");
  useEffect(() => {
    if (!open || group === undefined) return;
    const controller = new AbortController();
    const qs = group ? "?group_id=" + encodeURIComponent(group) : "";
    api<BGP>("/v1/bgp/" + asn + qs, { signal: controller.signal })
      .then(data => { if (!controller.signal.aborted) setResult(data); })
      .catch(e => { if (!controller.signal.aborted) setError(e instanceof Error ? e.message : t("暂时无法获取 BGP 数据，请稍后重试。")); });
    return () => controller.abort();
  }, [asn, group, open]);
  if (group === undefined) return <span>AS{asn}</span>;
  const label = t("BGP 路由查询") + " · AS" + asn;
  return (
    <>
      <button type="button" className="font-semibold text-[var(--brand-ink)] underline decoration-dotted underline-offset-4"
        title={label} aria-label={label} aria-expanded={open}
        onClick={() => { setResult(undefined); setError(""); setOpen(!open); }}>
        AS{asn}
      </button>
      {open && (
        <div role="status" className="order-last mt-1 w-full space-y-1 break-words border-l-2 border-[var(--brand-line)] pl-2 font-sans text-xs text-[var(--ink-2)]">
          {error || (!result ? t("加载中…") : <>
            <p className="font-semibold">{result.holder || "AS" + asn}</p>
            {result.announced != null && <p>{result.announced ? t("已宣告") : t("未观测到路由宣告")}</p>}
            <dl className="tabular-nums">
              {[[t("IPv4 前缀"), result.ipv4_prefixes], [t("IPv6 前缀"), result.ipv6_prefixes], [t("观测邻居"), result.neighbours]].map(([name, n]) =>
                n != null && <div key={name} className="flex justify-between gap-2"><dt>{name}</dt><dd>{n}</dd></div>)}
            </dl>
            {result.partial && <p>{t("部分数据暂不可用")}</p>}
            <a target="_blank" rel="noreferrer" className="text-[var(--brand-ink)]" href={"https://stat.ripe.net/AS" + asn}>
              RIPEstat ↗ {result.observed_at && new Date(result.observed_at).toLocaleString()}
            </a>
          </>)}
        </div>
      )}
    </>
  );
}
