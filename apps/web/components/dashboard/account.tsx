"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useState } from "react";
import { describeError, formatPrice } from "@patrik/api-client";
import { countryName, fill, flag, formatBytes, formatDate, formatNumber, messages } from "@patrik/i18n";
import { Alert, Badge, Button, Card, ConfirmDialog, EmptyState, ErrorState, Progress, Skeleton, Stat, Table, useToast } from "@patrik/ui";
import { useAuth, useLoad } from "@/lib/auth";
import { useLocale } from "@/components/forms";
import { PageTitle } from "./Shell";

function Loading() {
  return (
    <div className="flex flex-col gap-3">
      <Skeleton className="h-24" />
      <Skeleton className="h-40" />
    </div>
  );
}

export function Overview() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const { data, error, loading, reload } = useLoad(() => client.me.get(), [client]);
  const notes = useLoad(() => client.me.notifications(), [client]);
  if (loading) return <Loading />;
  if (error || !data) return <ErrorState message={describeError(error)} onRetry={reload} retryLabel={m.common.retry} />;
  const e = data.entitlements;
  return (
    <>
      <PageTitle>
        {m.dashboard.welcome}
        {data.display_name ? `, ${data.display_name}` : ""}
      </PageTitle>
      <div className="grid gap-4 sm:grid-cols-3">
        <Stat label={m.dashboard.plan} value={e.plan_name} hint={e.period_end ? `${e.cancel_at_period_end ? m.dashboard.ends : m.dashboard.renews}: ${formatDate(e.period_end, locale)}` : undefined} />
        <Stat label={m.dashboard.devicesUsed} value={`${formatNumber(e.active_devices, locale)} / ${formatNumber(e.device_limit, locale)}`} />
        <Stat label={m.dashboard.dataUsed} value={formatBytes(e.used_bytes, locale)}
          hint={e.data_limit_bytes ? `/ ${formatBytes(e.data_limit_bytes, locale)}` : m.common.unlimited} />
      </div>
      {e.data_limit_bytes && (
        <div className="mt-4">
          <Progress value={e.used_bytes} max={e.data_limit_bytes} />
        </div>
      )}
      {e.tier === "free" && (
        <div className="mt-6">
          <Link href={`/${locale}/dashboard/subscription`}>
            <Button>{m.dashboard.upgrade}</Button>
          </Link>
        </div>
      )}
      <Card
        className="mt-8"
        title={`${m.dashboard.notifications}${notes.data?.unread ? ` (${formatNumber(notes.data.unread, locale)})` : ""}`}
        actions={
          notes.data && notes.data.unread > 0 ? (
            <Button size="sm" variant="ghost" onClick={async () => {
              await client.me.markAllNotificationsRead();
              await notes.reload();
            }}>
              {m.dashboard.markAllRead}
            </Button>
          ) : undefined
        }
      >
        {notes.loading ? (
          <Skeleton />
        ) : notes.data && notes.data.notifications.length > 0 ? (
          <ul className="divide-y divide-border">
            {notes.data.notifications.map((n) => (
              <li key={n.id} className="py-3">
                <p className={`text-sm ${n.read_at ? "text-muted" : "font-medium"}`}>{n.title}</p>
                <p className="text-xs text-muted">
                  {n.body} · {formatDate(n.created_at, locale, true)}
                </p>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-sm text-muted">{m.common.none}</p>
        )}
      </Card>
    </>
  );
}

export function SubscriptionPage() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const toast = useToast();
  const wanted = useSearchParams()?.get("plan");
  const sub = useLoad(() => client.billing.subscription(), [client]);
  const plans = useLoad(() => client.billing.plans(), [client]);
  const [busy, setBusy] = useState<string | null>(null);
  const [confirmCancel, setConfirmCancel] = useState(false);

  async function act(key: string, f: () => Promise<unknown>) {
    setBusy(key);
    try {
      await f();
      await sub.reload();
      toast("ok", m.common.saved);
    } catch (e) {
      toast("danger", describeError(e));
    } finally {
      setBusy(null);
    }
  }

  if (sub.loading || plans.loading) return <Loading />;
  if (sub.error || !sub.data) return <ErrorState message={describeError(sub.error)} onRetry={sub.reload} retryLabel={m.common.retry} />;
  const s = sub.data;
  const paid = s.subscription && s.subscription.provider !== "none";
  return (
    <>
      <PageTitle>{m.dashboard.subscription}</PageTitle>
      {plans.data?.provider === "sandbox" && (
        <div className="mb-4">
          <Alert tone="info">{m.dashboard.sandboxNotice}</Alert>
        </div>
      )}
      <Card title={`${m.dashboard.plan}: ${s.entitlements.plan_name}`}>
        {s.subscription?.cancel_at_period_end && s.subscription.current_period_end && (
          <Alert tone="warn">{fill(m.dashboard.cancelNotice, { date: formatDate(s.subscription.current_period_end, locale) })}</Alert>
        )}
        <div className="mt-4 flex flex-wrap gap-2">
          {paid && !s.subscription?.cancel_at_period_end && (
            <Button variant="secondary" onClick={() => setConfirmCancel(true)}>
              {m.dashboard.cancelSubscription}
            </Button>
          )}
          {paid && s.subscription?.cancel_at_period_end && (
            <Button loading={busy === "resume"} onClick={() => act("resume", () => client.billing.resume())}>
              {m.dashboard.resumeSubscription}
            </Button>
          )}
        </div>
      </Card>
      <div className="mt-6 grid gap-4 md:grid-cols-3">
        {plans.data?.plans
          .filter((p) => p.tier === "premium")
          .map((p) => {
            const current = s.entitlements.plan_id === p.id;
            return (
              <Card key={p.id} title={p.name} className={wanted === p.id ? "border-brand" : undefined}>
                <p className="text-2xl font-bold">
                  {formatPrice(p.price_cents, p.currency, locale)}
                  <span className="text-sm font-normal text-muted"> {p.billing_interval === "year" ? m.common.perYear : m.common.perMonth}</span>
                </p>
                <Button
                  className="mt-4 w-full"
                  disabled={current}
                  loading={busy === p.id}
                  onClick={() =>
                    act(p.id, async () => {
                      if (paid) return client.billing.changePlan(p.id);
                      const r = await client.billing.checkout(p.id, locale);
                      if (r.status === "pending" && r.checkout_url) window.location.assign(r.checkout_url);
                    })
                  }
                >
                  {current ? m.common.current : paid ? m.dashboard.changePlan : m.dashboard.upgrade}
                </Button>
              </Card>
            );
          })}
      </div>
      <Card className="mt-6" title={m.dashboard.history}>
        <Table
          columns={[{ key: "kind", header: m.dashboard.statusCol }, { key: "plans", header: m.dashboard.plan }, { key: "date", header: m.dashboard.date }]}
          rows={s.history.map((h) => ({ kind: h.kind, plans: [h.from_plan, h.to_plan].filter(Boolean).join(" → "), date: formatDate(h.created_at, locale, true) }))}
          empty={m.common.none}
        />
      </Card>
      <ConfirmDialog
        open={confirmCancel}
        title={m.dashboard.cancelSubscription}
        message={s.subscription?.current_period_end ? fill(m.dashboard.cancelNotice, { date: formatDate(s.subscription.current_period_end, locale) }) : ""}
        confirmLabel={m.common.confirm}
        cancelLabel={m.common.cancel}
        danger
        busy={busy === "cancel"}
        onClose={() => setConfirmCancel(false)}
        onConfirm={() => act("cancel", () => client.billing.cancel()).then(() => setConfirmCancel(false))}
      />
    </>
  );
}

export function DevicesPage() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const toast = useToast();
  const { data, error, loading, reload } = useLoad(() => client.devices.list(), [client]);
  const [revoking, setRevoking] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  if (loading) return <Loading />;
  if (error || !data) return <ErrorState message={describeError(error)} onRetry={reload} retryLabel={m.common.retry} />;
  return (
    <>
      <PageTitle>{m.dashboard.devices}</PageTitle>
      {data.devices.length === 0 ? (
        <EmptyState title={m.dashboard.noDevices} action={<Link href={`/${locale}/dashboard/downloads`}><Button size="sm">{m.dashboard.downloads}</Button></Link>} />
      ) : (
        <Card>
          <Table
            columns={[
              { key: "name", header: m.common.appName },
              { key: "platform", header: "OS" },
              { key: "seen", header: m.dashboard.lastSeen },
              { key: "added", header: m.dashboard.added },
              { key: "actions", header: "", className: "text-end" },
            ]}
            rows={data.devices.map((d) => ({
              name: (
                <span className="flex items-center gap-2">
                  {d.name} {d.current && <Badge tone="brand">{m.dashboard.thisDevice}</Badge>}
                </span>
              ),
              platform: d.platform,
              seen: formatDate(d.last_seen_at, locale, true),
              added: formatDate(d.created_at, locale),
              actions: (
                <Button size="sm" variant="ghost" onClick={() => setRevoking(d.id)}>
                  {m.dashboard.revoke}
                </Button>
              ),
            }))}
          />
        </Card>
      )}
      <ConfirmDialog
        open={revoking !== null}
        title={m.dashboard.revoke}
        message={m.dashboard.revokeConfirm}
        confirmLabel={m.dashboard.revoke}
        cancelLabel={m.common.cancel}
        danger
        busy={busy}
        onClose={() => setRevoking(null)}
        onConfirm={async () => {
          if (!revoking) return;
          setBusy(true);
          try {
            await client.devices.revoke(revoking);
            toast("ok", m.common.saved);
            setRevoking(null);
            await reload();
          } catch (e) {
            toast("danger", describeError(e));
          } finally {
            setBusy(false);
          }
        }}
      />
    </>
  );
}

export function HistoryPage() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const me = useLoad(() => client.me.get(), [client]);
  const { data, error, loading, reload } = useLoad(() => client.me.connections(), [client]);
  if (loading || me.loading) return <Loading />;
  if (error || !data) return <ErrorState message={describeError(error)} onRetry={reload} retryLabel={m.common.retry} />;
  return (
    <>
      <PageTitle>{m.dashboard.history}</PageTitle>
      {me.data && !me.data.connection_history_enabled && (
        <div className="mb-4">
          <Alert tone="info">{m.dashboard.historyOff}</Alert>
        </div>
      )}
      <Card>
        <Table
          empty={m.dashboard.noHistory}
          columns={[
            { key: "device", header: m.dashboard.devices },
            { key: "server", header: m.vpn.servers },
            { key: "start", header: m.dashboard.date },
            { key: "traffic", header: `${m.vpn.download} / ${m.vpn.upload}` },
          ]}
          rows={data.connections.map((c) => ({
            device: c.device_name,
            server: c.country_code ? `${flag(c.country_code)} ${c.server_name ?? countryName(c.country_code, locale)}` : "—",
            start: formatDate(c.connected_at, locale, true),
            traffic: `${formatBytes(c.rx_bytes, locale)} / ${formatBytes(c.tx_bytes, locale)}`,
          }))}
        />
      </Card>
    </>
  );
}
