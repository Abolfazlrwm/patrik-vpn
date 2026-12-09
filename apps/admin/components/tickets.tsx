"use client";

import Link from "next/link";
import { useState } from "react";
import { describeError } from "@patrik/api-client";
import { formatDate } from "@patrik/i18n";
import { Badge, Button, Card, Select, Skeleton, Switch, Table, TextArea, useToast } from "@patrik/ui";
import { useAuth, useLoad } from "@/lib/auth";
import { ApiErrorView, Title } from "./AdminShell";

const prioTone = { low: "neutral", normal: "info", high: "warn", urgent: "danger" } as const;
const statusTone = { open: "info", pending: "warn", resolved: "ok", closed: "neutral" } as const;

export function TicketsPage() {
  const { client } = useAuth();
  const [status, setStatus] = useState("open");
  const [mine, setMine] = useState(false);
  const { data, error, loading, reload } = useLoad(
    () => client.admin.tickets({ status: status || undefined, assignee: mine ? "me" : undefined }),
    [client, status, mine],
  );
  return (
    <>
      <Title>Support tickets</Title>
      <div className="mb-4 flex flex-wrap items-center gap-4">
        <Select aria-label="Status" className="w-40" value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="">All</option>
          <option value="open">Open</option>
          <option value="pending">Pending</option>
          <option value="resolved">Resolved</option>
          <option value="closed">Closed</option>
        </Select>
        <div className="w-56">
          <Switch label="Assigned to me" checked={mine} onChange={setMine} />
        </div>
      </div>
      {loading ? (
        <Skeleton className="h-48" />
      ) : error || !data ? (
        <ApiErrorView error={error} onRetry={reload} />
      ) : (
        <Card>
          <Table
            empty="No tickets."
            columns={[{ key: "s", header: "Subject" }, { key: "u", header: "Customer" }, { key: "p", header: "Priority" }, { key: "st", header: "Status" }, { key: "t", header: "Updated" }]}
            rows={data.tickets.map((t) => ({
              s: <Link className="text-brand-strong hover:underline" href={`/tickets/${t.id}`}>#{t.number} {t.subject}</Link>,
              u: t.user_email ?? "—",
              p: <Badge tone={prioTone[t.priority]}>{t.priority}</Badge>,
              st: <Badge tone={statusTone[t.status]}>{t.status}</Badge>,
              t: formatDate(t.updated_at, "en", true),
            }))}
          />
        </Card>
      )}
    </>
  );
}

export function TicketPage({ id }: { id: string }) {
  const { client, user } = useAuth();
  const toast = useToast();
  const { data, error, loading, reload, setData } = useLoad(() => client.admin.ticket(id), [client, id]);
  const [body, setBody] = useState("");
  const [internal, setInternal] = useState(false);
  const [busy, setBusy] = useState(false);
  if (loading) return <Skeleton className="h-48" />;
  if (error || !data) return <ApiErrorView error={error} onRetry={reload} />;

  async function update(u: Parameters<typeof client.admin.updateTicket>[1]) {
    try {
      setData(await client.admin.updateTicket(id, u));
    } catch (e) {
      toast("danger", describeError(e));
    }
  }

  return (
    <>
      <Title>#{data.number} {data.subject}</Title>
      <div className="mb-4 flex flex-wrap items-center gap-3 text-sm">
        <span className="text-muted">{data.user_email}</span>
        <Select aria-label="Status" className="h-8 w-36" value={data.status} onChange={(e) => update({ status: e.target.value })}>
          {["open", "pending", "resolved", "closed"].map((s) => <option key={s} value={s}>{s}</option>)}
        </Select>
        <Select aria-label="Priority" className="h-8 w-36" value={data.priority} onChange={(e) => update({ priority: e.target.value })}>
          {["low", "normal", "high", "urgent"].map((s) => <option key={s} value={s}>{s}</option>)}
        </Select>
        {data.assignee_id === user?.id ? (
          <Button size="sm" variant="ghost" onClick={() => update({ unassign: true })}>Unassign</Button>
        ) : (
          <Button size="sm" variant="secondary" onClick={() => user && update({ assignee_id: user.id })}>Assign to me</Button>
        )}
      </div>
      <ol className="flex flex-col gap-3">
        {data.messages?.map((m) => (
          <li key={m.id} className={`rounded-xl border p-4 ${m.internal ? "border-warn/60 bg-warn/5" : m.author_kind === "staff" ? "border-brand/50" : "border-border bg-surface"}`}>
            <p className="mb-1 text-xs text-muted">
              {m.author_kind}{m.internal ? " · internal note" : ""} · {formatDate(m.created_at, "en", true)}
            </p>
            <p className="whitespace-pre-wrap text-sm">{m.body}</p>
          </li>
        ))}
      </ol>
      <Card className="mt-6">
        <TextArea aria-label="Reply" value={body} maxLength={10000} onChange={(e) => setBody(e.target.value)} />
        <div className="mt-3 flex items-center justify-between">
          <div className="w-72">
            <Switch label="Internal note (not visible to customer)" checked={internal} onChange={setInternal} />
          </div>
          <Button loading={busy} disabled={!body.trim()} onClick={async () => {
            setBusy(true);
            try {
              setData(await client.admin.replyTicket(id, body, internal));
              setBody("");
            } catch (e) {
              toast("danger", describeError(e));
            } finally {
              setBusy(false);
            }
          }}>
            {internal ? "Add note" : "Send reply"}
          </Button>
        </div>
      </Card>
    </>
  );
}
