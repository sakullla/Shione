import React, { useEffect, useState } from "react";
import { t } from "@/i18n";
import { api, apiPut } from "@/lib/api";
import { diagnosticReason, type Limits } from "@/lib/diagnostics";
import { AlertBanner, Modal, Toggle } from "@/components/ui";
import { useToast } from "@/context/ToastContext";

interface Policy extends Limits {
  enabled: boolean;
  entries?: string[];
  probe?: string;
  target?: string;
  parallel: number;
}
interface Settings {
  policy: Policy;
  capabilities: {
    available: boolean;
    reason?: string;
    mtr: boolean;
    features?: string[];
    services?: Record<string, Record<string, Pick<Limits, "family" | "protocol" | "port"> & { reason?: string }>>;
    probes?: Record<string, string[]>;
  };
}
const defaults: Policy = {
  enabled: false, family: 4, protocol: "icmp", port: 0, rounds: 5,
  hops: 24, timeout_seconds: 20, max_nodes: 5, parallel: 1,
};
const bounds = [
  ["rounds", "轮次", 30], ["hops", "最大跳数", 64], ["timeout_seconds", "每段超时（秒）", 90],
  ["max_nodes", "节点上限", 100], ["parallel", "任务内并发", 8],
] as const;

export function DiagnosticSettings({ backend, close }: {
  backend: { id: string; name: string }; close: () => void;
}) {
  const { confirm, toast } = useToast();
  const [settings, setSettings] = useState<Settings>();
  const [policy, setPolicy] = useState(defaults);
  const [entries, setEntries] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [retry, setRetry] = useState(0);
  const path = "/v1/admin/settings/diagnostics/" + encodeURIComponent(backend.id);
  useEffect(() => {
    let stopped = false;
    setError("");
    api<Settings>(path).then(data => {
      if (stopped) return;
      setSettings(data);
      setPolicy(data.policy.enabled ? data.policy : defaults);
      setEntries((data.policy.entries ?? []).join("\n"));
    }).catch(e => { if (!stopped) setError(e.message); });
    return () => { stopped = true; };
  }, [path, retry]);
  const cap = settings?.capabilities;
  const probes = [...new Set([...Object.keys(cap?.services ?? {}), ...Object.keys(cap?.probes ?? {}), policy.probe].filter(Boolean))];
  const targets = cap?.services?.[policy.probe ?? ""] ?? {};
  const names = [...new Set([...Object.keys(targets), ...(cap?.probes?.[policy.probe ?? ""] ?? []), policy.target].filter(Boolean))];
  const service = targets[policy.target ?? ""];
  const mismatch = service && (service.protocol !== policy.protocol || service.family !== policy.family || (service.port || 0) !== (policy.port || 0));
  const update = (next: Partial<Policy>) => setPolicy(prev => ({ ...prev, ...next }));

  async function save(event: React.FormEvent) {
    event.preventDefault();
    if (saving || !settings) return;
    const addresses = [...new Set(entries.split(/[\s,，]+/).filter(Boolean))];
    if (policy.enabled && addresses.length > 256) {
      setError(t("最多填写 256 个授权入口"));
      return;
    }
    if (settings.policy.enabled && !policy.enabled && !await confirm({
      title: t("关闭高级测试"), message: t("保存后会清除此后端的诊断策略和探针绑定，普通测速不受影响。"),
      confirmText: t("确认关闭"), danger: true,
    })) return;
    setSaving(true);
    setError("");
    try {
      await apiPut(path, policy.enabled ? { ...policy, entries: addresses } : { enabled: false });
      toast(t("诊断策略已保存"), "ok");
      close();
    } catch (e) {
      setError(e instanceof Error ? e.message : t("保存失败"));
    } finally { setSaving(false); }
  }

  return (
    <Modal open title={t("高级测试")} subtitle={backend.name} onClose={() => !saving && close()}>
      {!settings && !error && <p role="status">{t("加载中…")}</p>}
      {error && <AlertBanner tone="bad">{error}
        {!settings && <button className="btn-secondary mx-2 px-3" onClick={() => setRetry(n => n+1)}>{t("重试")}</button>}
      </AlertBanner>}
      {settings && (
        <form onSubmit={save} className="space-y-4 text-xs leading-relaxed">
          <fieldset className="min-w-0 space-y-4" disabled={saving}>
            <Toggle label={t("启用此后端的高级测试")} checked={policy.enabled} onChange={enabled => update({ enabled })}
              description={t("仅影响此后端。入口、探针和目标均留空时仅提供应用诊断。")} />
            <p className="rounded-xl bg-[var(--surface-2)] p-3">
              {cap?.available ? t("应用测试可用") : diagnosticReason(cap?.reason || "worker_unsupported")}
              {cap?.available && <> · {cap.mtr ? "MTR " + (cap.features ?? []).join(" / ") : diagnosticReason(cap.reason || "mtr_unavailable")}</>}
            </p>
            {policy.enabled && (
              <>
                <label className="block space-y-1">
                  <span>{t("授权节点入口 IP（每行一个，不支持网段）")}</span>
                  <textarea className="field-input font-mono" rows={3} value={entries} onChange={e => setEntries(e.target.value)} />
                </label>
                <div className="grid grid-cols-2 gap-3">
                  <label>{t("地址族")}
                    <select className="field-input" value={policy.family} onChange={e => update({ family: Number(e.target.value) })}>
                      <option value={4}>IPv4</option><option value={6}>IPv6</option>
                    </select>
                  </label>
                  <label>{t("协议")}
                    <select className="field-input" value={policy.protocol} onChange={e => update({ protocol: e.target.value, port: 0 })}>
                      {["icmp","tcp","udp"].map(v => <option key={v} value={v}>{v.toUpperCase()}</option>)}
                    </select>
                  </label>
                  {policy.protocol !== "icmp" && <label>{t("服务端口")}
                    <input className="field-input" type="number" min={1} max={65535} required value={policy.port || ""}
                      onChange={e => update({ port: Number(e.target.value) })} />
                  </label>}
                  {bounds.map(([key, label, max]) => (
                    <label key={key}>{t(label)} · 1–{max}
                      <input type="number" className="field-input" min={1} max={max} required value={policy[key] || ""}
                        onChange={e => update({ [key]: Number(e.target.value) })} />
                    </label>
                  ))}
                </div>
                <p className="text-[var(--muted)]">{t("仅绑定已部署并获授权的探针。探针须对应上方授权入口，位置不能由地区或 ASN 推断。")}</p>
                <div className="grid gap-3 sm:grid-cols-2">
                  <label>{t("出口探针")}
                    <select className="field-input" value={policy.probe || ""} onChange={e => update({ probe: e.target.value, target: "" })}>
                      <option value="">{t("不绑定")}</option>
                      {probes.map(v => <option key={v} value={v}>{v}</option>)}
                    </select>
                  </label>
                  {policy.probe && <label>{t("预设目标")}
                    <select className="field-input" value={policy.target || ""} required onChange={e => update({ target: e.target.value })}>
                      <option value="">{t("请选择")}</option>
                      {names.map(v => <option key={v} value={v}>{v}</option>)}
                    </select>
                  </label>}
                </div>
                {policy.probe && <p role="status">
                  {service && <>IPv{service.family} · {service.protocol.toUpperCase()} {service.port || ""} </>}
                  {(!service || service.reason || mismatch) && diagnosticReason(service?.reason || (mismatch ? "mode_unsupported" : "probe_unavailable"))}
                </p>}
              </>
            )}
          </fieldset>
          <div className="flex justify-end gap-2">
            <button type="button" disabled={saving} className="btn-secondary rounded-lg px-4 py-2" onClick={close}>{t("取消")}</button>
            <button disabled={saving} className="btn-primary rounded-lg px-4 py-2">{saving ? t("保存中…") : t("保存")}</button>
          </div>
        </form>
      )}
    </Modal>
  );
}
