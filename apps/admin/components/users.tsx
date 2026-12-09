"use client";

import Link from "next/link";
import { useState } from "react";
import { describeError } from "@patrik/api-client";
import { formatBytes, formatDate } from "@patrik/i18n";
import { Badge, Button, Card, ConfirmDialog, Dialog, Field, Input, Select, Skeleton, Stat, Table, useToast } from "@patrik/ui";
import { useAuth, useLoad } from "@/lib/auth";
import { ApiErrorView, Title } from "./AdminShell";

const ROLES = ["super_admin", "admin", "support_agent", "infra_operator", "analyst"];

export function UsersPage() {
  const { client } = useAuth();
  const [query, setQuery] = useState("");
  const [submitted, setSubmitted] = useState("");
  const [status, setStatus] = useState("");
  const [page, setPage] = useState(0);
  const { data, error, loading, reload } = useLoad(
    () => client.admin.users({ query: submitted || undefined, status: status || undefined, limit: 50, offset: page * 50 }),
    [client, submitted, status, page],
  );
  return (
    <>
      <Title>Users</Title>
      <form className="mb-4 flex flex-wrap gap-2" onSubmit={(e) => {
        e.preventDefault();
        setPage(0);
        setSubmitted(query.trim());
      }}>
        <Input aria-label="Search by e-mail or id" placeholder="Search e-mail or user id" className="w-72" value={query} maxLength={254} onChange={(e) => setQuery(e.target.value)} />
        <Select aria-label="Status" className="w-40" value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="">All statuses</option>
          <option value="active">Active</option>
          <option value="suspended">Suspended</option>
        </Select>
        <Button type="submit">Search</Button>
      </form>
      {loading ? (
        <Skeleton className="h-64" />
      ) : error || !data ? (
        <ApiErrorView error={error} onRetry={reload} />
      ) : (
        <Card>
          <Table
            empty="No users match."
            columns={[{ key: "e", header: "E-mail" }, { key: "s", header: "Status" }, { key: "p", header: "Plan" }, { key: "d", header: "Devices" }, { key: "c", header: "Created" }]}
            rows={data.users.map((u) => ({
              e: (
                <Link className="text-brand-strong hover:underline" href={`/users/${u.id}`}>
                  {u.email}
                </Link>
              ),
              s: (
                <span className="flex gap-1">
                  <Badge tone={u.status === "active" ? "ok" : "danger"}>{u.status}</Badge>
                  {u.mfa_enabled && <Badge tone="info">MFA</Badge>}
                  {u.roles.length > 0 && <Badge tone="brand">staff</Badge>}
                </span>
              ),
              p: u.plan_id ?? "—",
              d: u.devices,
              c: formatDate(u.created_at, "en"),
            }))}
          />
          <div className="mt-4 flex justify-between">
            <Button size="sm" variant="secondary" disabled={page === 0} onClick={() => setPage(page - 1)}>Previous</Button>
            <Button size="sm" variant="secondary" disabled={data.users.length < 50} onClick={() => setPage(page + 1)}>Next</Button>
          </div>
        </Card>
      )}
    </>
  );
}

export function UserDetail({ id }: { id: string }) {
  const { client } = useAuth();
  const toast = useToast();
  const { data, error, loading, reload } = useLoad(() => client.admin.user(id), [client, id]);
  const events = useLoad(() => client.admin.userSecurityEvents(id), [client, id]);
  const [reason, setReason] = useState("");
  const [suspendOpen, setSuspendOpen] = useState(false);
  const [grantOpen, setGrantOpen] = useState(false);
  const [plan, setPlan] = useState("premium_monthly");
  const [days, setDays] = useState(30);
  const [roles, setRoles] = useState<string[] | null>(null);
  const [busy, setBusy] = useState<string | null>(null);

  async function act(key: string, f: () => Promise<unknown>, done: string) {
    setBusy(key);
    try {
      await f();
      toast("ok", done);
      await reload();
    } catch (e) {
      toast("danger", describeError(e));
    } finally {
      setBusy(null);
    }
  }

  if (loading) return <Skeleton className="h-64" />;
  if (error || !data) return <ApiErrorView error={error} onRetry={reload} />;
  const u = data.user;
  const e = data.entitlements;
  const currentRoles = roles ?? u.roles;
  return (
    <>
      <Title
        actions={
          u.status === "active" ? (
            <Button variant="danger" onClick={() => setSuspendOpen(true)}>Suspend</Button>
          ) : (
            <Button loading={busy === "unsuspend"} onClick={() => act("unsuspend", () => client.admin.unsuspend(id), "Account reactivated")}>Reactivate</Button>
          )
        }
      >
        {u.email}
      </Title>
      <div className="grid gap-4 sm:grid-cols-4">
        <Stat label="Status" value={u.status} />
        <Stat label="Plan" value={e.plan_name} hint={e.period_end ? `until ${formatDate(e.period_end, "en")}` : undefined} />
        <Stat label="Data this month" value={formatBytes(e.used_bytes, "en")} hint={e.data_limit_bytes ? `of ${formatBytes(e.data_limit_bytes, "en")}` : "unlimited"} />
        <Stat label="Active sessions" value={data.active_sessions} />
      </div>
      <div className="mt-6 grid gap-6 lg:grid-cols-2">
        <Card title="Subscription" actions={<Button size="sm" variant="secondary" onClick={() => setGrantOpen(true)}>Change plan</Button>}>
          <Table
            empty="No history."
            columns={[{ key: "k", header: "Event" }, { key: "p", header: "Plans" }, { key: "t", header: "Date" }]}
            rows={data.subscription_history.map((h) => ({ k: String(h.kind), p: [h.from_plan, h.to_plan].filter(Boolean).join(" → "), t: formatDate(String(h.created_at), "en", true) }))}
          />
        </Card>
        <Card title="Roles">
          <div className="flex flex-wrap gap-3">
            {ROLES.map((r) => (
              <label key={r} className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={currentRoles.includes(r)}
                  onChange={(ev) => setRoles(ev.target.checked ? [...currentRoles, r] : currentRoles.filter((x) => x !== r))} />
                {r}
              </label>
            ))}
          </div>
          <p className="mt-2 text-xs text-muted">Only super admins can change roles; the change is audited.</p>
          <Button size="sm" className="mt-3" disabled={roles === null} loading={busy === "roles"}
            onClick={() => act("roles", () => client.admin.setRoles(id, currentRoles), "Roles updated").then(() => setRoles(null))}>
            Save roles
          </Button>
        </Card>
        <Card title="Devices">
          <Table
            empty="No devices."
            columns={[{ key: "n", header: "Name" }, { key: "p", header: "Platform" }, { key: "s", header: "Last seen" }, { key: "a", header: "" }]}
            rows={data.devices.map((d) => ({
              n: String(d.name),
              p: String(d.platform),
              s: d.revoked_at ? <Badge tone="danger">revoked</Badge> : formatDate(d.last_seen_at as string | null, "en", true),
              a: !d.revoked_at && (
                <Button size="sm" variant="ghost" loading={busy === d.id} onClick={() => act(String(d.id), () => client.admin.revokeDevice(String(d.id)), "Device revoked")}>
                  Revoke
                </Button>
              ),
            }))}
          />
        </Card>
        <Card title="Security events">
          {events.error ? (
            <ApiErrorView error={events.error} />
          ) : (
            <Table
              empty="None."
              columns={[{ key: "k", header: "Event" }, { key: "p", header: "Prefix" }, { key: "t", header: "Time" }]}
              rows={(events.data?.events ?? []).slice(0, 30).map((ev) => ({ k: ev.kind, p: ev.ip_prefix || "—", t: formatDate(ev.created_at, "en", true) }))}
            />
          )}
        </Card>
      </div>
      <ConfirmDialog
        open={suspendOpen}
        title="Suspend account"
        danger
        busy={busy === "suspend"}
        confirmLabel="Suspend"
        cancelLabel="Cancel"
        onClose={() => setSuspendOpen(false)}
        onConfirm={() => act("suspend", () => client.admin.suspend(id, reason), "Account suspended").then(() => setSuspendOpen(false))}
        message={
          <Field label="Reason (stored in the audit log)" htmlFor="reason">
            <Input id="reason" maxLength={500} value={reason} onChange={(ev) => setReason(ev.target.value)} />
          </Field>
        }
      />
      <Dialog open={grantOpen} onClose={() => setGrantOpen(false)} title="Change plan"
        footer={
          <>
            <Button variant="secondary" onClick={() => setGrantOpen(false)}>Cancel</Button>
            <Button loading={busy === "grant"}
              onClick={() => act("grant", () => client.admin.setSubscription(id, plan, days, reason || "admin change"), "Plan updated").then(() => setGrantOpen(false))}>
              Apply
            </Button>
          </>
        }>
        <div className="flex flex-col gap-3">
          <Field label="Plan" htmlFor="plan">
            <Select id="plan" value={plan} onChange={(ev) => setPlan(ev.target.value)}>
              <option value="free">Free</option>
              <option value="premium_monthly">Premium Monthly</option>
              <option value="premium_annual">Premium Annual</option>
            </Select>
          </Field>
          {plan !== "free" && (
            <Field label="Period (days)" htmlFor="days">
              <Input id="days" type="number" min={1} max={3660} value={days} onChange={(ev) => setDays(Number(ev.target.value))} />
            </Field>
          )}
          <Field label="Reason" htmlFor="greason">
            <Input id="greason" maxLength={500} value={reason} onChange={(ev) => setReason(ev.target.value)} />
          </Field>
          <p className="text-xs text-muted">Provider-managed (paid) subscriptions must be changed at the payment provider.</p>
        </div>
      </Dialog>
    </>
  );
}
