"use client";

import { useState } from "react";
import { describeError } from "@patrik/api-client";
import { formatBytes, formatDate, formatNumber } from "@patrik/i18n";
import { Badge, BarChart, Button, Card, Input, Select, Skeleton, Stat, Switch, Table, Tabs, useToast } from "@patrik/ui";
import { useAuth, useLoad } from "@/lib/auth";
import { ApiErrorView, Title } from "./AdminShell";

const sevTone = { info: "info", warning: "warn", critical: "danger" } as const;

export function OverviewPage() {
  const { client } = useAuth();
  const { data, error, loading, reload } = useLoad(() => client.admin.overview(), [client]);
  if (loading) return <Skeleton className="h-64" />;
  if (error || !data) return <ApiErrorView error={error} onRetry={reload} />;
  const o = data.overview;
  return (
    <>
      <Title actions={<Button size="sm" variant="secondary" onClick={reload}>Refresh</Button>}>Overview</Title>
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Stat label="Registered users" value={formatNumber(o.users_total, "en")} hint={`+${o.users_new_7d} in 7 days`} />
        <Stat label="Active premium subscriptions" value={formatNumber(o.active_premium_subscriptions, "en")} />
        <Stat label="Active devices" value={formatNumber(o.active_devices, "en")} hint={`${o.devices_seen_24h} seen in 24 h`} />
        <Stat label="Connected peers (handshake < 3 min)" value={formatNumber(o.connected_peers, "en")} />
        <Stat label="Nodes online" value={o.nodes_online} hint={`${o.nodes_offline} offline · ${o.nodes_maintenance} maintenance · ${o.nodes_pending} pending`} />
        <Stat label="Traffic (24 h)" value={formatBytes(o.traffic_24h_rx_bytes + o.traffic_24h_tx_bytes, "en")} hint="aggregated per node" />
        <Stat label="Open tickets" value={o.open_tickets} />
        <Stat label="Failed logins (24 h)" value={o.failed_logins_24h} hint={`${o.open_alerts} open alerts`} />
      </div>
      <Card className="mt-6" title="Recent alerts">
        <Table
          empty="No open alerts."
          columns={[{ key: "sev", header: "Severity" }, { key: "msg", header: "Message" }, { key: "node", header: "Node" }, { key: "at", header: "Since" }]}
          rows={data.recent_alerts.map((a) => ({
            sev: <Badge tone={sevTone[a.severity]}>{a.severity}</Badge>,
            msg: a.message,
            node: a.hostname ?? "—",
            at: formatDate(a.created_at, "en", true),
          }))}
        />
      </Card>
      <p className="mt-4 text-xs text-muted">Generated {formatDate(data.generated_at, "en", true)}. Figures are computed from stored data only.</p>
    </>
  );
}

export function TrafficPage() {
  const { client } = useAuth();
  const [bucket, setBucket] = useState<"hour" | "day">("hour");
  const [days, setDays] = useState(7);
  const { data, error, loading, reload } = useLoad(
    () => client.admin.traffic({ bucket, from: new Date(Date.now() - days * 86400_000).toISOString() }),
    [client, bucket, days],
  );
  return (
    <>
      <Title>Traffic</Title>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <Tabs value={bucket} onChange={setBucket} items={[{ value: "hour", label: "Hourly" }, { value: "day", label: "Daily" }]} />
        <Select aria-label="Range" className="w-40" value={days} onChange={(e) => setDays(Number(e.target.value))}>
          <option value={1}>Last 24 hours</option>
          <option value={7}>Last 7 days</option>
          <option value={30}>Last 30 days</option>
        </Select>
      </div>
      {loading ? (
        <Skeleton className="h-64" />
      ) : error || !data ? (
        <ApiErrorView error={error} onRetry={reload} />
      ) : (
        <>
          <Card title="Total bytes (rx + tx)">
            {data.series.length === 0 ? (
              <p className="text-sm text-muted">No traffic recorded in this range.</p>
            ) : (
              <BarChart label="Traffic over time" data={data.series.map((p) => ({ label: formatDate(p.bucket, "en", true), value: Number(p.rx_bytes) + Number(p.tx_bytes) }))} />
            )}
          </Card>
          <Card className="mt-6" title="Per server">
            <Table
              columns={[{ key: "s", header: "Server" }, { key: "t", header: "Traffic" }, { key: "p", header: "Peak peers / capacity" }]}
              rows={data.per_server.map((s) => ({
                s: `${s.country_code} · ${s.name}`,
                t: formatBytes(Number(s.rx_bytes) + Number(s.tx_bytes), "en"),
                p: `${s.peak_peers} / ${s.capacity}`,
              }))}
            />
          </Card>
          <p className="mt-3 text-xs text-muted">Only aggregate byte counters per node are stored — no destinations or per-user traffic.</p>
        </>
      )}
    </>
  );
}

export function SecurityPage() {
  const { client } = useAuth();
  const [tab, setTab] = useState<"failed" | "sessions" | "audit">("failed");
  const [action, setAction] = useState("");
  const failed = useLoad(() => client.admin.failedLogins(), [client]);
  const sessions = useLoad(() => client.admin.staffSessions(), [client]);
  const audit = useLoad(() => client.admin.auditLogs({ action: action || undefined, limit: 200 }), [client, action]);
  return (
    <>
      <Title>Security</Title>
      <Tabs value={tab} onChange={setTab} items={[{ value: "failed", label: "Failed logins" }, { value: "sessions", label: "Staff sessions" }, { value: "audit", label: "Audit log" }]} />
      <div className="mt-4">
        {tab === "failed" &&
          (failed.error ? (
            <ApiErrorView error={failed.error} onRetry={failed.reload} />
          ) : (
            <div className="grid gap-6">
              <Card title="Failures by network prefix (24 h)">
                <Table
                  empty="No failed logins."
                  columns={[{ key: "p", header: "Prefix" }, { key: "f", header: "Failures" }, { key: "a", header: "Accounts" }, { key: "l", header: "Last" }]}
                  rows={(failed.data?.by_ip_prefix ?? []).map((r) => ({ p: String(r.ip_prefix || "—"), f: String(r.failures), a: String(r.accounts), l: formatDate(String(r.last_seen), "en", true) }))}
                />
              </Card>
              <Card title="Recent authentication events">
                <Table
                  empty="None."
                  columns={[{ key: "k", header: "Event" }, { key: "u", header: "Account" }, { key: "p", header: "Prefix" }, { key: "t", header: "Time" }]}
                  rows={(failed.data?.recent ?? []).map((r) => ({ k: String(r.kind), u: String(r.email ?? "unknown"), p: String(r.ip_prefix || "—"), t: formatDate(String(r.created_at), "en", true) }))}
                />
              </Card>
            </div>
          ))}
        {tab === "sessions" &&
          (sessions.error ? (
            <ApiErrorView error={sessions.error} onRetry={sessions.reload} />
          ) : (
            <Card>
              <Table
                columns={[{ key: "e", header: "Staff" }, { key: "r", header: "Roles" }, { key: "m", header: "MFA" }, { key: "l", header: "Last used" }]}
                rows={(sessions.data?.sessions ?? []).map((s) => ({
                  e: String(s.email),
                  r: (s.roles as string[]).join(", "),
                  m: s.mfa_verified ? <Badge tone="ok">yes</Badge> : <Badge tone="warn">no</Badge>,
                  l: formatDate(String(s.last_used_at), "en", true),
                }))}
              />
            </Card>
          ))}
        {tab === "audit" && (
          <Card actions={<Input aria-label="Filter by action prefix" placeholder="action prefix, e.g. user." className="w-64" value={action} onChange={(e) => setAction(e.target.value)} />}>
            {audit.error ? (
              <ApiErrorView error={audit.error} onRetry={audit.reload} />
            ) : (
              <Table
                empty="No entries."
                columns={[{ key: "t", header: "Time" }, { key: "a", header: "Actor" }, { key: "x", header: "Action" }, { key: "g", header: "Target" }]}
                rows={(audit.data?.entries ?? []).map((e) => ({
                  t: formatDate(e.created_at, "en", true),
                  a: e.actor_email || "system",
                  x: <code>{e.action}</code>,
                  g: `${e.target_type}:${e.target_id.slice(0, 8)}`,
                }))}
              />
            )}
          </Card>
        )}
      </div>
    </>
  );
}

export function FlagsPage() {
  const { client } = useAuth();
  const toast = useToast();
  const { data, error, loading, reload, setData } = useLoad(() => client.admin.flags(), [client]);
  if (loading) return <Skeleton className="h-40" />;
  if (error || !data) return <ApiErrorView error={error} onRetry={reload} />;
  return (
    <>
      <Title>Feature flags</Title>
      <Card>
        {data.flags.map((f) => (
          <Switch
            key={f.key}
            label={<code>{f.key}</code>}
            description={f.description}
            checked={f.enabled}
            onChange={async (v) => {
              try {
                await client.admin.setFlag(f.key, v);
                setData({ flags: data.flags.map((x) => (x.key === f.key ? { ...x, enabled: v } : x)) });
                toast("ok", `${f.key} ${v ? "enabled" : "disabled"}`);
              } catch (e) {
                toast("danger", describeError(e));
              }
            }}
          />
        ))}
      </Card>
    </>
  );
}
