import { useEffect, useState } from "react";
import { describeError } from "@patrik/api-client";
import { formatBytes, formatDate, formatNumber, messages } from "@patrik/i18n";
import { Badge, Button, Card, ConfirmDialog, ErrorState, Progress, Skeleton, Stat, Table, useToast } from "@patrik/ui";
import { daemonApi } from "../lib/native";
import { useSession } from "../lib/session";
import type { UiSettings } from "../lib/settings";

export function AccountPage({ settings }: { settings: UiSettings }) {
  const l = settings.locale;
  const m = messages(l);
  const { client, user, signOut, deviceId } = useSession();
  const toast = useToast();
  const [data, setData] = useState<Awaited<ReturnType<typeof client.me.get>> | null>(null);
  const [devices, setDevices] = useState<Awaited<ReturnType<typeof client.devices.list>>["devices"]>([]);
  const [error, setError] = useState<unknown>(null);
  const [rotating, setRotating] = useState(false);
  const [confirmRotate, setConfirmRotate] = useState(false);

  const load = async () => {
    try {
      setError(null);
      const [me, d] = await Promise.all([client.me.get(), client.devices.list()]);
      setData(me);
      setDevices(d.devices);
    } catch (e) {
      setError(e);
    }
  };
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  if (error) return <ErrorState message={describeError(error)} onRetry={load} retryLabel={m.common.retry} />;
  if (!data) return <Skeleton className="h-48" />;
  const e = data.entitlements;

  // Two-phase key rotation: the new public key is registered first, then the
  // daemon activates the private key. If registration fails nothing changes.
  async function rotate() {
    if (!deviceId) return;
    setRotating(true);
    try {
      const { pending_public_key } = await daemonApi.rotateKey();
      try {
        await client.devices.rotateKey(deviceId, pending_public_key);
      } catch (err) {
        await daemonApi.discardKey();
        throw err;
      }
      await daemonApi.commitKey();
      toast("ok", m.common.saved);
      setConfirmRotate(false);
      await load();
    } catch (err) {
      toast("danger", describeError(err));
    } finally {
      setRotating(false);
    }
  }

  return (
    <div className="mx-auto flex max-w-2xl flex-col gap-5">
      <Card title={user?.email} actions={<Button variant="secondary" size="sm" onClick={() => void signOut()}>{m.common.signOut}</Button>}>
        <div className="grid gap-3 sm:grid-cols-3">
          <Stat label={m.dashboard.plan} value={e.plan_name} hint={e.period_end ? formatDate(e.period_end, l) : undefined} />
          <Stat label={m.dashboard.devicesUsed} value={`${formatNumber(e.active_devices, l)} / ${formatNumber(e.device_limit, l)}`} />
          <Stat label={m.dashboard.dataUsed} value={formatBytes(e.used_bytes, l)} hint={e.data_limit_bytes ? `/ ${formatBytes(e.data_limit_bytes, l)}` : m.common.unlimited} />
        </div>
        {e.data_limit_bytes && <div className="mt-3"><Progress value={e.used_bytes} max={e.data_limit_bytes} /></div>}
      </Card>
      <Card title={m.dashboard.devices} actions={deviceId && <Button size="sm" variant="ghost" onClick={() => setConfirmRotate(true)}>{m.vpn.rotateKey}</Button>}>
        <Table
          empty={m.dashboard.noDevices}
          columns={[{ key: "n", header: m.common.appName }, { key: "s", header: m.dashboard.lastSeen }]}
          rows={devices.map((d) => ({
            n: <span className="flex items-center gap-2">{d.name} {d.id === deviceId && <Badge tone="brand">{m.dashboard.thisDevice}</Badge>}</span>,
            s: formatDate(d.last_seen_at, l, true),
          }))}
        />
      </Card>
      <ConfirmDialog
        open={confirmRotate}
        title={m.vpn.rotateKey}
        message={m.vpn.rotateKeyHint}
        confirmLabel={m.common.confirm}
        cancelLabel={m.common.cancel}
        busy={rotating}
        onClose={() => setConfirmRotate(false)}
        onConfirm={rotate}
      />
    </div>
  );
}
