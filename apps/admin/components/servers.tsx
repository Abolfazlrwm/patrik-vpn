"use client";

import { useState, type FormEvent } from "react";
import { describeError, type AdminNode, type AdminServer } from "@patrik/api-client";
import { countryName, flag, formatDate } from "@patrik/i18n";
import { Alert, Badge, Button, Card, ConfirmDialog, Dialog, Field, Input, Select, Skeleton, Switch, Table, useToast } from "@patrik/ui";
import { useAuth, useLoad } from "@/lib/auth";
import { ApiErrorView, Title } from "./AdminShell";

function nodeHealth(n: AdminNode): { tone: "ok" | "warn" | "danger" | "neutral"; label: string } {
  if (!n.enrolled) return { tone: "neutral", label: "awaiting enrollment" };
  if (n.status !== "active") return { tone: "warn", label: n.status };
  const age = n.last_heartbeat_at ? (Date.now() - new Date(n.last_heartbeat_at).getTime()) / 1000 : Infinity;
  if (age > 90) return { tone: "danger", label: "offline" };
  return { tone: "ok", label: "online" };
}

export function ServersPage() {
  const { client } = useAuth();
  const toast = useToast();
  const { data, error, loading, reload } = useLoad(() => client.admin.servers(), [client]);
  const [creating, setCreating] = useState(false);
  const [nodeFor, setNodeFor] = useState<AdminServer | null>(null);
  const [token, setToken] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<AdminServer | null>(null);
  const [busy, setBusy] = useState<string | null>(null);

  async function act(key: string, f: () => Promise<unknown>, msg: string) {
    setBusy(key);
    try {
      await f();
      toast("ok", msg);
      await reload();
    } catch (e) {
      toast("danger", describeError(e));
    } finally {
      setBusy(null);
    }
  }

  return (
    <>
      <Title actions={<Button onClick={() => setCreating(true)}>Add server</Button>}>Servers</Title>
      {token && (
        <div className="mb-6">
          <Alert tone="warn">
            <p className="font-medium">Enrollment token (shown once, valid 24 h):</p>
            <code className="mt-2 block break-all font-mono text-xs">{token}</code>
            <p className="mt-2 text-xs">Provide it to the node agent as PATRIK_NODE_ENROLLMENT_TOKEN. It is stored only as a hash.</p>
            <Button size="sm" variant="secondary" className="mt-2" onClick={() => setToken(null)}>I stored it</Button>
          </Alert>
        </div>
      )}
      {loading ? (
        <Skeleton className="h-64" />
      ) : error || !data ? (
        <ApiErrorView error={error} onRetry={reload} />
      ) : data.servers.length === 0 ? (
        <Card><p className="text-sm text-muted">No servers yet. Add a server, then add a node and enroll it with the node agent.</p></Card>
      ) : (
        <div className="flex flex-col gap-4">
          {data.servers.map((s) => (
            <Card
              key={s.id}
              title={
                <span className="flex flex-wrap items-center gap-2">
                  {flag(s.country_code)} {s.name} <span className="text-sm font-normal text-muted">{s.city}, {countryName(s.country_code, "en")}</span>
                  <Badge tone={s.tier === "premium" ? "brand" : "neutral"}>{s.tier}</Badge>
                  {s.multihop_entry && <Badge tone="info">multi-hop entry</Badge>}
                </span>
              }
              actions={
                <div className="flex gap-2">
                  <Select aria-label="Server status" className="h-8 w-36" value={s.status}
                    onChange={(e) => act(s.id, () => client.admin.updateServer(s.id, { status: e.target.value as AdminServer["status"] }), "Server updated")}>
                    <option value="active">active</option>
                    <option value="maintenance">maintenance</option>
                    <option value="disabled">disabled</option>
                  </Select>
                  <Button size="sm" variant="secondary" onClick={() => setNodeFor(s)}>Add node</Button>
                  <Button size="sm" variant="ghost" onClick={() => setDeleting(s)}>Delete</Button>
                </div>
              }
            >
              <Table
                empty="No nodes."
                columns={[
                  { key: "h", header: "Node" },
                  { key: "s", header: "Health" },
                  { key: "l", header: "Load / peers" },
                  { key: "v", header: "Peer sync" },
                  { key: "p", header: "Protocols" },
                  { key: "a", header: "" },
                ]}
                rows={s.nodes.map((n) => {
                  const h = nodeHealth(n);
                  return {
                    h: (
                      <span>
                        <span className="font-medium">{n.hostname}</span>
                        <span className="block text-xs text-muted" dir="ltr">{n.public_ipv4}:{n.wg_port} · {n.tunnel_ipv4_cidr}</span>
                      </span>
                    ),
                    s: (
                      <span>
                        <Badge tone={h.tone}>{h.label}</Badge>
                        <span className="block text-xs text-muted">{n.last_heartbeat_at ? formatDate(n.last_heartbeat_at, "en", true) : "never"}</span>
                      </span>
                    ),
                    l: `${Math.round(n.load_percent)}% · ${n.active_peers}/${n.capacity} (${n.configured_peers} configured)`,
                    v: n.applied_version >= n.peer_version ? <Badge tone="ok">in sync</Badge> : <Badge tone="warn">{n.applied_version}/{n.peer_version}</Badge>,
                    p: n.protocols.map((p) => p.id.replace("wireguard-", "wg-")).join(", "),
                    a: (
                      <div className="flex gap-1">
                        {n.enrolled && (
                          <Button size="sm" variant="ghost" loading={busy === n.id}
                            onClick={() => act(n.id, () => client.admin.updateNode(n.id, { status: n.status === "active" ? "maintenance" : "active" }), "Node updated")}>
                            {n.status === "active" ? "Maintenance" : "Activate"}
                          </Button>
                        )}
                        <Button size="sm" variant="ghost" onClick={() => act(n.id + "-re", async () => setToken((await client.admin.reenrollNode(n.id)).enrollment_token), "New enrollment token issued")}>
                          Re-enroll
                        </Button>
                      </div>
                    ),
                  };
                })}
              />
            </Card>
          ))}
        </div>
      )}
      <ServerDialog open={creating} onClose={() => setCreating(false)} onCreated={reload} />
      <NodeDialog server={nodeFor} onClose={() => setNodeFor(null)} onCreated={async (t) => {
        setToken(t);
        await reload();
      }} />
      <ConfirmDialog
        open={deleting !== null}
        danger
        title="Delete server"
        message={`Delete ${deleting?.name} and all its nodes? Connected users will be disconnected.`}
        confirmLabel="Delete"
        cancelLabel="Cancel"
        busy={busy === "delete"}
        onClose={() => setDeleting(null)}
        onConfirm={() => deleting && act("delete", () => client.admin.deleteServer(deleting.id), "Server deleted").then(() => setDeleting(null))}
      />
      <p className="mt-6 text-xs text-muted">
        Node agents pull configuration from the API; nodes expose no management port. Provisioning steps are in DEPLOYMENT.md.
      </p>
    </>
  );
}

function ServerDialog({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated: () => Promise<void> }) {
  const { client } = useAuth();
  const toast = useToast();
  const [f, setF] = useState({ name: "", country_code: "", city: "", region: "", tier: "premium" as "free" | "premium", multihop_entry: false });
  const [busy, setBusy] = useState(false);
  const valid = f.name.trim() && /^[A-Za-z]{2}$/.test(f.country_code) && f.city.trim();
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!valid) return;
    setBusy(true);
    try {
      await client.admin.createServer({ ...f, country_code: f.country_code.toUpperCase() });
      toast("ok", "Server created");
      onClose();
      await onCreated();
    } catch (err) {
      toast("danger", describeError(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog open={open} onClose={onClose} title="Add server">
      <form onSubmit={submit} className="flex flex-col gap-3">
        <Field label="Name" htmlFor="sn"><Input id="sn" maxLength={64} value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field>
        <Field label="Country code (ISO 3166-1)" htmlFor="sc"><Input id="sc" maxLength={2} value={f.country_code} onChange={(e) => setF({ ...f, country_code: e.target.value })} /></Field>
        <Field label="City" htmlFor="sci"><Input id="sci" maxLength={64} value={f.city} onChange={(e) => setF({ ...f, city: e.target.value })} /></Field>
        <Field label="Region" htmlFor="sr"><Input id="sr" maxLength={32} value={f.region} onChange={(e) => setF({ ...f, region: e.target.value })} /></Field>
        <Field label="Tier" htmlFor="st">
          <Select id="st" value={f.tier} onChange={(e) => setF({ ...f, tier: e.target.value as "free" | "premium" })}>
            <option value="premium">premium</option>
            <option value="free">free</option>
          </Select>
        </Field>
        <Switch label="Multi-hop entry server" checked={f.multihop_entry} onChange={(v) => setF({ ...f, multihop_entry: v })} />
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>Cancel</Button>
          <Button type="submit" loading={busy} disabled={!valid}>Create</Button>
        </div>
      </form>
    </Dialog>
  );
}

function NodeDialog({ server, onClose, onCreated }: { server: AdminServer | null; onClose: () => void; onCreated: (token: string) => Promise<void> }) {
  const { client } = useAuth();
  const toast = useToast();
  const [f, setF] = useState({ hostname: "", public_ipv4: "", wg_port: 51820, tunnel_ipv4_cidr: "10.64.0.0/16", tunnel_ipv6_cidr: "", capacity: 1000 });
  const [busy, setBusy] = useState(false);
  const valid = /^[a-z0-9.-]+$/.test(f.hostname) && /^\d{1,3}(\.\d{1,3}){3}$/.test(f.public_ipv4) && f.tunnel_ipv4_cidr.includes("/");
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!server || !valid) return;
    setBusy(true);
    try {
      const r = await client.admin.createNode(server.id, { ...f, tunnel_ipv6_cidr: f.tunnel_ipv6_cidr || undefined });
      onClose();
      await onCreated(r.enrollment_token);
    } catch (err) {
      toast("danger", describeError(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog open={server !== null} onClose={onClose} title={`Add node to ${server?.name ?? ""}`}>
      <form onSubmit={submit} className="flex flex-col gap-3">
        <Field label="Hostname" htmlFor="nh"><Input id="nh" value={f.hostname} onChange={(e) => setF({ ...f, hostname: e.target.value.toLowerCase() })} /></Field>
        <Field label="Public IPv4" htmlFor="ni"><Input id="ni" dir="ltr" value={f.public_ipv4} onChange={(e) => setF({ ...f, public_ipv4: e.target.value })} /></Field>
        <Field label="WireGuard UDP port" htmlFor="np"><Input id="np" type="number" value={f.wg_port} onChange={(e) => setF({ ...f, wg_port: Number(e.target.value) })} /></Field>
        <Field label="Tunnel IPv4 network (private, /16–/24)" htmlFor="nc"><Input id="nc" dir="ltr" value={f.tunnel_ipv4_cidr} onChange={(e) => setF({ ...f, tunnel_ipv4_cidr: e.target.value })} /></Field>
        <Field label="Tunnel IPv6 network (ULA, optional)" htmlFor="n6"><Input id="n6" dir="ltr" placeholder="fd64:1:2::/64" value={f.tunnel_ipv6_cidr} onChange={(e) => setF({ ...f, tunnel_ipv6_cidr: e.target.value })} /></Field>
        <Field label="Capacity (peers)" htmlFor="ncap"><Input id="ncap" type="number" min={1} value={f.capacity} onChange={(e) => setF({ ...f, capacity: Number(e.target.value) })} /></Field>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>Cancel</Button>
          <Button type="submit" loading={busy} disabled={!valid}>Create node</Button>
        </div>
      </form>
    </Dialog>
  );
}
