import type * as T from "./types";

/** Error returned by the API with a stable machine-readable code. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly fields?: Record<string, string>;
  readonly retryAfter?: number;

  constructor(status: number, body: T.ApiErrorBody | undefined, retryAfter?: number) {
    super(body?.message ?? `request failed with status ${status}`);
    this.name = "ApiError";
    this.status = status;
    this.code = body?.code ?? (status === 0 ? "network_error" : "http_error");
    this.fields = body?.fields;
    this.retryAfter = retryAfter;
  }
}

export interface TokenStore {
  getAccessToken(): string | null;
  setTokens(result: T.AuthResult | null): void | Promise<void>;
  /** Native clients return their stored refresh token; browsers rely on the cookie. */
  getRefreshToken?(): string | null | Promise<string | null>;
}

export interface ClientOptions {
  /** Base URL including the API prefix origin, e.g. "https://api.example.com" or "/api". */
  baseUrl: string;
  client: T.ClientKind;
  tokens: TokenStore;
  fetch?: typeof fetch;
  /** Called when refreshing failed and the user must sign in again. */
  onSessionExpired?: () => void;
}

type Method = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

/** Creates a typed API client with transparent access-token refresh. */
export function createClient(opts: ClientOptions) {
  const doFetch = opts.fetch ?? globalThis.fetch.bind(globalThis);
  const browser = opts.client === "web" || opts.client === "admin";
  let refreshing: Promise<boolean> | null = null;

  async function raw<R>(method: Method, path: string, body?: unknown, auth = true): Promise<R> {
    const headers: Record<string, string> = { Accept: "application/json" };
    if (body !== undefined) headers["Content-Type"] = "application/json";
    const token = opts.tokens.getAccessToken();
    if (auth && token) headers.Authorization = `Bearer ${token}`;
    let res: Response;
    try {
      res = await doFetch(opts.baseUrl + path, {
        method,
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
        credentials: browser ? "include" : "omit",
      });
    } catch {
      throw new ApiError(0, { code: "network_error", message: "The service could not be reached. Check your connection." });
    }
    if (res.status === 204) return undefined as R;
    const text = await res.text();
    const json = text ? safeParse(text) : undefined;
    if (!res.ok) {
      const retry = Number(res.headers.get("Retry-After") ?? "") || undefined;
      throw new ApiError(res.status, (json as { error?: T.ApiErrorBody } | undefined)?.error, retry);
    }
    return json as R;
  }

  async function refresh(): Promise<boolean> {
    if (!refreshing) {
      refreshing = (async () => {
        try {
          const rt = browser ? null : await opts.tokens.getRefreshToken?.();
          if (!browser && !rt) return false;
          const res = await doFetch(opts.baseUrl + "/v1/auth/refresh", {
            method: "POST",
            headers: browser
              ? { "X-Patrik-CSRF": "1" }
              : { "Content-Type": "application/json" },
            body: browser ? undefined : JSON.stringify({ refresh_token: rt }),
            credentials: browser ? "include" : "omit",
          });
          if (!res.ok) {
            await opts.tokens.setTokens(null);
            return false;
          }
          await opts.tokens.setTokens((await res.json()) as T.AuthResult);
          return true;
        } catch {
          return false;
        } finally {
          setTimeout(() => (refreshing = null), 0);
        }
      })();
    }
    return refreshing;
  }

  async function call<R>(method: Method, path: string, body?: unknown): Promise<R> {
    try {
      return await raw<R>(method, path, body);
    } catch (e) {
      if (e instanceof ApiError && e.status === 401 && (e.code === "invalid_token" || e.code === "unauthorized")) {
        if (await refresh()) return raw<R>(method, path, body);
        opts.onSessionExpired?.();
      }
      throw e;
    }
  }

  const q = (params: Record<string, string | number | boolean | undefined>) => {
    const s = new URLSearchParams();
    for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== "") s.set(k, String(v));
    const str = s.toString();
    return str ? `?${str}` : "";
  };

  return {
    refresh,
    auth: {
      register: async (email: string, password: string, locale: "en" | "fa" = "en") => {
        const r = await raw<T.AuthResult>("POST", "/v1/auth/register", { email, password, locale, client: opts.client }, false);
        await opts.tokens.setTokens(r);
        return r;
      },
      login: async (input: { email: string; password: string; totp_code?: string; recovery_code?: string; device_id?: string }) => {
        const r = await raw<T.AuthResult>("POST", "/v1/auth/login", { ...input, client: opts.client }, false);
        await opts.tokens.setTokens(r);
        return r;
      },
      logout: async () => {
        try {
          await call<void>("POST", "/v1/auth/logout");
        } finally {
          await opts.tokens.setTokens(null);
        }
      },
      verifyEmail: (token: string) => raw<void>("POST", "/v1/auth/verify-email", { token }, false),
      resendVerification: () => call<void>("POST", "/v1/auth/resend-verification"),
      forgotPassword: (email: string) => raw<void>("POST", "/v1/auth/password/forgot", { email }, false),
      resetPassword: (token: string, new_password: string) => raw<void>("POST", "/v1/auth/password/reset", { token, new_password }, false),
      changePassword: (current_password: string, new_password: string) =>
        call<void>("POST", "/v1/auth/password/change", { current_password, new_password }),
      mfaSetup: () => call<{ secret: string; otpauth_url: string }>("POST", "/v1/auth/mfa/setup"),
      mfaEnable: (code: string) => call<{ recovery_codes: string[] }>("POST", "/v1/auth/mfa/enable", { code }),
      mfaDisable: (password: string, code: string) => call<void>("POST", "/v1/auth/mfa/disable", { password, code }),
    },
    me: {
      get: () => call<T.Profile>("GET", "/v1/me"),
      updateProfile: (p: Partial<Pick<T.Profile, "display_name" | "locale" | "timezone">>) => call<T.Profile>("PATCH", "/v1/me/profile", p),
      updatePrivacy: (p: Partial<Pick<T.Profile, "analytics_opt_in" | "marketing_opt_in" | "connection_history_enabled">>) =>
        call<T.Profile>("PATCH", "/v1/me/privacy", p),
      sessions: () => call<{ sessions: T.Session[] }>("GET", "/v1/me/sessions"),
      revokeSession: (id: string) => call<void>("DELETE", `/v1/me/sessions/${encodeURIComponent(id)}`),
      revokeOtherSessions: () => call<void>("POST", "/v1/me/sessions/revoke-others"),
      securityEvents: () => call<{ events: T.SecurityEvent[] }>("GET", "/v1/me/security-events"),
      connections: () => call<{ connections: T.Connection[] }>("GET", "/v1/me/connections"),
      exportData: () => call<Record<string, unknown>>("GET", "/v1/me/export"),
      deleteAccount: (password: string) => call<void>("DELETE", "/v1/me", { password, confirm: "DELETE" }),
      notifications: () => call<{ notifications: T.Notification[]; unread: number }>("GET", "/v1/me/notifications"),
      markNotificationRead: (id: string) => call<void>("POST", `/v1/me/notifications/${encodeURIComponent(id)}/read`),
      markAllNotificationsRead: () => call<void>("POST", "/v1/me/notifications/read-all"),
    },
    devices: {
      list: () => call<{ devices: T.Device[] }>("GET", "/v1/devices"),
      create: (d: { name: string; platform: T.Device["platform"]; wg_public_key: string; client_version?: string }) =>
        call<T.Device>("POST", "/v1/devices", d),
      rename: (id: string, name: string) => call<void>("PATCH", `/v1/devices/${encodeURIComponent(id)}`, { name }),
      revoke: (id: string) => call<void>("DELETE", `/v1/devices/${encodeURIComponent(id)}`),
      rotateKey: (id: string, wg_public_key: string) => call<void>("POST", `/v1/devices/${encodeURIComponent(id)}/rotate-key`, { wg_public_key }),
      reportStatus: (id: string, s: { event: "connected" | "disconnected" | "error" | "heartbeat"; server_id?: string; protocol?: string;
        rx_bytes?: number; tx_bytes?: number; error_code?: string; client_version?: string }) =>
        call<void>("POST", `/v1/devices/${encodeURIComponent(id)}/status`, s),
    },
    vpn: {
      servers: () => call<{ servers: T.Server[] }>("GET", "/v1/vpn/servers"),
      protocols: () => raw<{ protocols: T.Protocol[] }>("GET", "/v1/vpn/protocols", undefined, false),
      config: (r: { device_id: string; server_id: string; protocol?: string; entry_server_id?: string }) =>
        call<T.ConfigResponse>("POST", "/v1/vpn/config", r),
      revokeConfig: (id: string) => call<void>("DELETE", `/v1/vpn/config/${encodeURIComponent(id)}`),
      limits: () => call<T.Entitlements>("GET", "/v1/vpn/limits"),
      routingPolicy: () => raw<T.RoutingPolicy>("GET", "/v1/vpn/routing-policy", undefined, false),
      recommend: (r: { protocol?: string; country_code?: string; latencies: { server_id: string; rtt_ms?: number | null; failed?: boolean }[]; limit?: number }) =>
        call<{ ranking: T.ScoreBreakdown[] }>("POST", "/v1/vpn/recommend", r),
      status: () => raw<T.ServiceStatus>("GET", "/v1/status", undefined, false),
    },
    billing: {
      plans: () => raw<{ plans: T.Plan[]; provider: string }>("GET", "/v1/plans", undefined, false),
      subscription: () => call<{ subscription: T.Subscription | null; entitlements: T.Entitlements; history: T.SubscriptionHistoryEntry[] }>("GET", "/v1/subscription"),
      checkout: (plan_id: string, locale: "en" | "fa") =>
        call<{ status: "active" | "pending"; checkout_url?: string; subscription?: T.Subscription }>("POST", "/v1/subscription/checkout", { plan_id, locale }),
      changePlan: (plan_id: string) => call<{ subscription: T.Subscription }>("POST", "/v1/subscription/change", { plan_id }),
      cancel: () => call<{ subscription: T.Subscription }>("POST", "/v1/subscription/cancel"),
      resume: () => call<{ subscription: T.Subscription }>("POST", "/v1/subscription/resume"),
      invoices: () => call<{ invoices: T.Invoice[] }>("GET", "/v1/billing/invoices"),
      payments: () => call<{ payments: T.Payment[] }>("GET", "/v1/billing/payments"),
    },
    support: {
      list: () => call<{ tickets: T.Ticket[] }>("GET", "/v1/support/tickets"),
      create: (t: { subject: string; body: string; priority?: "low" | "normal" | "high" }) => call<T.Ticket>("POST", "/v1/support/tickets", t),
      get: (id: string) => call<T.Ticket>("GET", `/v1/support/tickets/${encodeURIComponent(id)}`),
      reply: (id: string, body: string) => call<T.Ticket>("POST", `/v1/support/tickets/${encodeURIComponent(id)}/messages`, { body }),
      close: (id: string) => call<void>("POST", `/v1/support/tickets/${encodeURIComponent(id)}/close`),
    },
    admin: {
      overview: () => call<{ overview: T.AdminOverview; recent_alerts: T.Alert[]; generated_at: string }>("GET", "/v1/admin/overview"),
      alerts: (open = false) => call<{ alerts: T.Alert[] }>("GET", `/v1/admin/alerts${q({ open })}`),
      users: (p: { query?: string; status?: string; plan?: string; staff?: boolean; limit?: number; offset?: number }) =>
        call<{ users: T.AdminUserRow[] }>("GET", `/v1/admin/users${q(p)}`),
      user: (id: string) => call<{ user: T.AdminUserRow; entitlements: T.Entitlements; devices: Record<string, unknown>[];
        active_sessions: number; subscription_history: Record<string, unknown>[] }>("GET", `/v1/admin/users/${encodeURIComponent(id)}`),
      suspend: (id: string, reason: string) => call<void>("POST", `/v1/admin/users/${encodeURIComponent(id)}/suspend`, { reason }),
      unsuspend: (id: string) => call<void>("POST", `/v1/admin/users/${encodeURIComponent(id)}/unsuspend`),
      setSubscription: (id: string, plan_id: string, period_days: number, reason: string) =>
        call<unknown>("PUT", `/v1/admin/users/${encodeURIComponent(id)}/subscription`, { plan_id, period_days, reason }),
      setRoles: (id: string, roles: string[]) => call<void>("PUT", `/v1/admin/users/${encodeURIComponent(id)}/roles`, { roles }),
      userSecurityEvents: (id: string) => call<{ events: T.SecurityEvent[] }>("GET", `/v1/admin/users/${encodeURIComponent(id)}/security-events`),
      revokeDevice: (id: string) => call<void>("DELETE", `/v1/admin/devices/${encodeURIComponent(id)}`),
      roles: () => call<{ roles: { id: string; description: string; permissions: string[] }[] }>("GET", "/v1/admin/roles"),
      servers: () => call<{ servers: T.AdminServer[] }>("GET", "/v1/admin/servers"),
      createServer: (s: Partial<T.AdminServer>) => call<{ id: string }>("POST", "/v1/admin/servers", s),
      updateServer: (id: string, s: Partial<T.AdminServer>) => call<void>("PATCH", `/v1/admin/servers/${encodeURIComponent(id)}`, s),
      deleteServer: (id: string) => call<void>("DELETE", `/v1/admin/servers/${encodeURIComponent(id)}`),
      createNode: (serverId: string, n: { hostname: string; public_ipv4: string; public_ipv6?: string; wg_port?: number;
        tunnel_ipv4_cidr: string; tunnel_ipv6_cidr?: string; capacity?: number }) =>
        call<{ id: string; enrollment_token: string; enrollment_expires_at: string }>("POST", `/v1/admin/servers/${encodeURIComponent(serverId)}/nodes`, n),
      updateNode: (id: string, n: { status?: string; capacity?: number }) => call<void>("PATCH", `/v1/admin/nodes/${encodeURIComponent(id)}`, n),
      reenrollNode: (id: string) => call<{ enrollment_token: string; enrollment_expires_at: string }>("POST", `/v1/admin/nodes/${encodeURIComponent(id)}/enrollment`),
      deleteNode: (id: string) => call<void>("DELETE", `/v1/admin/nodes/${encodeURIComponent(id)}`),
      traffic: (p: { from?: string; to?: string; bucket?: "hour" | "day"; server_id?: string }) =>
        call<{ from: string; to: string; bucket: string; series: T.TrafficPoint[]; per_server: Record<string, unknown>[] }>("GET", `/v1/admin/traffic${q(p)}`),
      auditLogs: (p: { action?: string; actor_id?: string; limit?: number; offset?: number }) =>
        call<{ entries: T.AuditEntry[] }>("GET", `/v1/admin/audit-logs${q(p)}`),
      failedLogins: () => call<{ by_ip_prefix: Record<string, unknown>[]; recent: Record<string, unknown>[] }>("GET", "/v1/admin/security/failed-logins"),
      staffSessions: () => call<{ sessions: Record<string, unknown>[] }>("GET", "/v1/admin/security/sessions"),
      flags: () => call<{ flags: T.FeatureFlag[] }>("GET", "/v1/admin/feature-flags"),
      setFlag: (key: string, enabled: boolean, rollout_percent?: number) =>
        call<void>("PUT", `/v1/admin/feature-flags/${encodeURIComponent(key)}`, { enabled, rollout_percent }),
      tickets: (p: { status?: string; priority?: string; assignee?: "me" }) => call<{ tickets: T.Ticket[] }>("GET", `/v1/admin/tickets${q(p)}`),
      ticket: (id: string) => call<T.Ticket>("GET", `/v1/admin/tickets/${encodeURIComponent(id)}`),
      updateTicket: (id: string, u: { status?: string; priority?: string; assignee_id?: string; unassign?: boolean }) =>
        call<T.Ticket>("PATCH", `/v1/admin/tickets/${encodeURIComponent(id)}`, u),
      replyTicket: (id: string, body: string, internal: boolean) =>
        call<T.Ticket>("POST", `/v1/admin/tickets/${encodeURIComponent(id)}/messages`, { body, internal }),
    },
  };
}

export type PatrikClient = ReturnType<typeof createClient>;

function safeParse(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}
