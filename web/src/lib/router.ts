export type PrimaryPage =
  | "test"
  | "subscriptions"
  | "history"
  | "schedules"
  | "account"
  | "admin";

export type AdminModule =
  | "overview"
  | "backends"
  | "testing"
  | "integrations"
  | "members";

export interface ParsedRoute {
  page: PrimaryPage;
  rawPage: string;
  id: string;
  inviteId?: string;
  shareToken?: string;
  compareA?: string;
  compareB?: string;
  bookmarkKind?: "task" | "draft" | "rule";
  bookmarkKey?: string;
  accountTab?: "profile" | "usage" | "rules";
  historyTab?: "tasks" | "trends";
  subscriptionId?: string;
  adminModule: AdminModule;
  adminSub: string;
}

export interface LocationLike {
  href: string;
  pathname?: string;
  hash: string;
}

const LEGACY_ADMIN_MAP: Record<string, [AdminModule, string]> = {
  overview: ["overview", ""],
  backends: ["backends", ""],
  testing: ["testing", "targets"],
  targets: ["testing", "targets"],
  speed: ["testing", "targets"],
  probes: ["testing", "probes"],
  scripts: ["testing", "scripts"],
  integrations: ["integrations", ""],
  telegram: ["integrations", "telegram"],
  substore: ["integrations", "substore"],
  compat: ["integrations", "compat"],
  members: ["members", "accounts"],
  accounts: ["members", "accounts"],
  groups: ["members", "groups"],
  report: ["members", "report"],
  retention: ["members", "retention"],
  audit: ["members", "audit"],
};

export function resolveAdminRoute(rawKey: string): {
  module: AdminModule;
  sub: string;
} {
  const clean = String(rawKey || "").replace(/^\/+|\/+$/g, "");
  if (!clean) return { module: "overview", sub: "" };
  const [first, second = ""] = clean.split("/");
  const mapped = LEGACY_ADMIN_MAP[first];
  if (mapped) {
    return {
      module: mapped[0],
      sub: second || mapped[1],
    };
  }
  return { module: "overview", sub: "" };
}

function safeDecode(raw: string): string {
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

export function parseLocation(loc: LocationLike = window.location): ParsedRoute {
  const url = new URL(loc.href);
  const pathname = loc.pathname ?? url.pathname;
  const sharePathMatch = /^\/share\/([^/?#]+)\/?$/i.exec(pathname);
  if (sharePathMatch && (!loc.hash || loc.hash === "#")) {
    const token = safeDecode(sharePathMatch[1]).trim();
    return {
      page: "history",
      rawPage: "share",
      id: token,
      shareToken: token,
      adminModule: "overview",
      adminSub: "",
    };
  }

  if (!loc.hash || loc.hash === "#") {
    if (url.searchParams.has("invite")) {
      const inviteId = (url.searchParams.get("invite") || "").trim();
      return {
        page: "test",
        rawPage: "invite",
        id: inviteId,
        inviteId,
        adminModule: "overview",
        adminSub: "",
      };
    }
    if (url.searchParams.has("report")) {
      return {
        page: "history",
        rawPage: "task",
        id: url.searchParams.get("report") || "",
        bookmarkKind: "task",
        bookmarkKey: url.searchParams.get("report") || "",
        adminModule: "overview",
        adminSub: "",
      };
    }
    if (url.searchParams.has("draft")) {
      return {
        page: "test",
        rawPage: "draft",
        id: url.searchParams.get("draft") || "",
        bookmarkKind: "draft",
        bookmarkKey: url.searchParams.get("draft") || "",
        adminModule: "overview",
        adminSub: "",
      };
    }
    if (url.searchParams.has("rule")) {
      return {
        page: "test",
        rawPage: "rule",
        id: url.searchParams.get("rule") || "",
        bookmarkKind: "rule",
        bookmarkKey: url.searchParams.get("rule") || "",
        adminModule: "overview",
        adminSub: "",
      };
    }
  }

  const rawHash = loc.hash.replace(/^#\/?/, "");
  const qIdx = rawHash.indexOf("?");
  const hashPath = qIdx >= 0 ? rawHash.slice(0, qIdx) : rawHash;
  const hashQuery = qIdx >= 0 ? rawHash.slice(qIdx + 1) : "";
  const hashParams = new URLSearchParams(hashQuery);

  const parts = hashPath.split("/").filter(Boolean);
  const first = parts[0] || "home";
  const rest = parts.slice(1).map(safeDecode).join("/");

  switch (first) {
    case "share": {
      const token = rest.trim();
      return {
        page: "history",
        rawPage: "share",
        id: token,
        shareToken: token,
        adminModule: "overview",
        adminSub: "",
      };
    }
    case "compare": {
      const compareA = (hashParams.get("a") || "").trim();
      const compareB = (hashParams.get("b") || "").trim();
      return {
        page: "history",
        rawPage: "compare",
        id: compareA && compareB ? `${compareA}:${compareB}` : "",
        compareA,
        compareB,
        adminModule: "overview",
        adminSub: "",
      };
    }
    case "invite": {
      const inviteId = rest.trim();
      return {
        page: "test",
        rawPage: "invite",
        id: inviteId,
        inviteId,
        adminModule: "overview",
        adminSub: "",
      };
    }
    case "home":
    case "new":
    case "test": {
      const subId = (hashParams.get("sub") || "").trim();
      return {
        page: "test",
        rawPage: first,
        id: "",
        subscriptionId: subId || undefined,
        adminModule: "overview",
        adminSub: "",
      };
    }
    case "subscriptions":
    case "subscription": {
      const subId = rest.trim();
      return {
        page: "subscriptions",
        rawPage: "subscriptions",
        id: subId,
        subscriptionId: subId || undefined,
        adminModule: "overview",
        adminSub: "",
      };
    }
    case "schedules":
    case "schedule": {
      const subId = (hashParams.get("sub") || "").trim();
      return {
        page: "schedules",
        rawPage: "schedules",
        id: rest.trim(),
        subscriptionId: subId || undefined,
        adminModule: "overview",
        adminSub: "",
      };
    }
    case "draft":
      return {
        page: "test",
        rawPage: "draft",
        id: rest,
        bookmarkKind: "draft",
        bookmarkKey: rest,
        adminModule: "overview",
        adminSub: "",
      };
    case "rule":
      return {
        page: "test",
        rawPage: "rule",
        id: rest,
        bookmarkKind: "rule",
        bookmarkKey: rest,
        adminModule: "overview",
        adminSub: "",
      };
    case "history": {
      const tab = hashParams.get("tab") === "trends" ? "trends" : "tasks";
      const subId = (hashParams.get("sub") || "").trim();
      return {
        page: "history",
        rawPage: "history",
        id: "",
        historyTab: tab,
        subscriptionId: subId || undefined,
        adminModule: "overview",
        adminSub: "",
      };
    }
    case "task":
      return {
        page: "history",
        rawPage: "task",
        id: rest,
        bookmarkKind: "task",
        bookmarkKey: rest,
        adminModule: "overview",
        adminSub: "",
      };
    case "account":
      return {
        page: "account",
        rawPage: "account",
        id: rest,
        accountTab:
          rest === "usage" ? "usage" : rest === "rules" ? "rules" : "profile",
        adminModule: "overview",
        adminSub: "",
      };
    case "usage":
      return {
        page: "account",
        rawPage: "usage",
        id: "",
        accountTab: "usage",
        adminModule: "overview",
        adminSub: "",
      };
    case "rules":
      return {
        page: "account",
        rawPage: "rules",
        id: "",
        accountTab: "rules",
        adminModule: "overview",
        adminSub: "",
      };
    case "admin": {
      const resolved = resolveAdminRoute(rest);
      return {
        page: "admin",
        rawPage: "admin",
        id: rest,
        adminModule: resolved.module,
        adminSub: resolved.sub,
      };
    }
    default:
      return {
        page: "test",
        rawPage: "home",
        id: "",
        adminModule: "overview",
        adminSub: "",
      };
  }
}

export function navigateTo(hash: string): void {
  const url = new URL(window.location.href);
  if (/^\/share\//i.test(url.pathname)) {
    url.pathname = "/";
  }
  url.searchParams.delete("invite");
  url.searchParams.delete("report");
  url.searchParams.delete("draft");
  url.searchParams.delete("rule");
  const targetHash = hash.startsWith("#") ? hash : "#" + hash;
  url.hash = targetHash;
  if (url.href !== window.location.href) {
    window.history.pushState(null, "", url);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  }
}
