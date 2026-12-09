"use client";

import Link from "next/link";
import { useState, type FormEvent } from "react";
import { describeError, formatPrice } from "@patrik/api-client";
import { formatDate, messages } from "@patrik/i18n";
import { Badge, Button, Card, Dialog, EmptyState, ErrorState, Field, Input, Select, Skeleton, Table, TextArea, useToast } from "@patrik/ui";
import { useAuth, useLoad } from "@/lib/auth";
import { useLocale } from "@/components/forms";
import { PageTitle } from "./Shell";

const statusTone = { open: "info", pending: "warn", resolved: "ok", closed: "neutral" } as const;

export function SupportList() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const toast = useToast();
  const { data, error, loading, reload } = useLoad(() => client.support.list(), [client]);
  const [open, setOpen] = useState(false);
  const [subject, setSubject] = useState("");
  const [body, setBody] = useState("");
  const [priority, setPriority] = useState<"low" | "normal" | "high">("normal");
  const [busy, setBusy] = useState(false);

  async function create(e: FormEvent) {
    e.preventDefault();
    if (subject.trim().length < 3 || !body.trim()) return;
    setBusy(true);
    try {
      await client.support.create({ subject, body, priority });
      setOpen(false);
      setSubject("");
      setBody("");
      await reload();
    } catch (err) {
      toast("danger", describeError(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <PageTitle actions={<Button onClick={() => setOpen(true)}>{m.dashboard.newTicket}</Button>}>{m.dashboard.tickets}</PageTitle>
      {loading ? (
        <Skeleton className="h-32" />
      ) : error || !data ? (
        <ErrorState message={describeError(error)} onRetry={reload} retryLabel={m.common.retry} />
      ) : data.tickets.length === 0 ? (
        <EmptyState title={m.dashboard.noTickets} />
      ) : (
        <Card>
          <Table
            columns={[{ key: "subject", header: m.dashboard.subject }, { key: "status", header: m.dashboard.statusCol }, { key: "date", header: m.dashboard.date }]}
            rows={data.tickets.map((t) => ({
              subject: (
                <Link href={`/${locale}/dashboard/support/${t.id}`} className="text-brand-strong hover:underline">
                  #{t.number} {t.subject}
                </Link>
              ),
              status: <Badge tone={statusTone[t.status]}>{t.status}</Badge>,
              date: formatDate(t.updated_at, locale, true),
            }))}
          />
        </Card>
      )}
      <Dialog open={open} onClose={() => setOpen(false)} title={m.dashboard.newTicket}>
        <form onSubmit={create} className="flex flex-col gap-3">
          <Field label={m.dashboard.subject} htmlFor="subj">
            <Input id="subj" maxLength={160} value={subject} onChange={(e) => setSubject(e.target.value)} required minLength={3} />
          </Field>
          <Field label="Priority" htmlFor="prio">
            <Select id="prio" value={priority} onChange={(e) => setPriority(e.target.value as typeof priority)}>
              <option value="low">low</option>
              <option value="normal">normal</option>
              <option value="high">high</option>
            </Select>
          </Field>
          <Field label={m.dashboard.message} htmlFor="msg">
            <TextArea id="msg" maxLength={10000} value={body} onChange={(e) => setBody(e.target.value)} required />
          </Field>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" onClick={() => setOpen(false)}>
              {m.common.cancel}
            </Button>
            <Button type="submit" loading={busy} disabled={subject.trim().length < 3 || !body.trim()}>
              {m.dashboard.send}
            </Button>
          </div>
        </form>
      </Dialog>
    </>
  );
}

export function TicketDetail({ id }: { id: string }) {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const toast = useToast();
  const { data, error, loading, reload, setData } = useLoad(() => client.support.get(id), [client, id]);
  const [reply, setReply] = useState("");
  const [busy, setBusy] = useState(false);
  if (loading) return <Skeleton className="h-48" />;
  if (error || !data) return <ErrorState message={describeError(error)} onRetry={reload} retryLabel={m.common.retry} />;
  return (
    <>
      <PageTitle
        actions={
          data.status !== "closed" && (
            <Button variant="secondary" onClick={async () => {
              await client.support.close(id);
              await reload();
            }}>
              {m.dashboard.closeTicket}
            </Button>
          )
        }
      >
        #{data.number} {data.subject}
      </PageTitle>
      <ol className="flex flex-col gap-3">
        {data.messages?.map((msg) => (
          <li key={msg.id} className={`rounded-xl border p-4 ${msg.author_kind === "staff" ? "border-brand/50 bg-brand/5" : "border-border bg-surface"}`}>
            <p className="mb-1 text-xs text-muted">
              {msg.author_kind === "staff" ? "PATRIK VPN" : m.dashboard.profile} · {formatDate(msg.created_at, locale, true)}
            </p>
            <p className="whitespace-pre-wrap text-sm">{msg.body}</p>
          </li>
        ))}
      </ol>
      {data.status !== "closed" && (
        <form
          className="mt-6 flex flex-col gap-3"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!reply.trim()) return;
            setBusy(true);
            try {
              setData(await client.support.reply(id, reply));
              setReply("");
            } catch (err) {
              toast("danger", describeError(err));
            } finally {
              setBusy(false);
            }
          }}
        >
          <Field label={m.dashboard.reply} htmlFor="reply">
            <TextArea id="reply" value={reply} onChange={(e) => setReply(e.target.value)} maxLength={10000} />
          </Field>
          <Button type="submit" loading={busy} disabled={!reply.trim()} className="self-end">
            {m.dashboard.send}
          </Button>
        </form>
      )}
    </>
  );
}

export function BillingPage() {
  const locale = useLocale();
  const m = messages(locale);
  const { client } = useAuth();
  const inv = useLoad(() => client.billing.invoices(), [client]);
  const pay = useLoad(() => client.billing.payments(), [client]);
  return (
    <>
      <PageTitle>{m.dashboard.billing}</PageTitle>
      <Card title={m.dashboard.invoices}>
        {inv.loading ? (
          <Skeleton className="h-20" />
        ) : inv.error ? (
          <ErrorState message={describeError(inv.error)} onRetry={inv.reload} />
        ) : (
          <Table
            empty={m.dashboard.noInvoices}
            columns={[{ key: "n", header: "#" }, { key: "amount", header: m.dashboard.amount }, { key: "status", header: m.dashboard.statusCol }, { key: "date", header: m.dashboard.date }]}
            rows={(inv.data?.invoices ?? []).map((i) => ({
              n: i.hosted_url ? <a className="text-brand-strong underline" href={i.hosted_url} rel="noreferrer noopener" target="_blank">{i.number}</a> : i.number,
              amount: formatPrice(i.amount_cents, i.currency, locale),
              status: <Badge tone={i.status === "paid" ? "ok" : "warn"}>{i.status}</Badge>,
              date: formatDate(i.issued_at, locale),
            }))}
          />
        )}
      </Card>
      <Card className="mt-6" title={m.dashboard.payments}>
        {pay.loading ? (
          <Skeleton className="h-20" />
        ) : (
          <Table
            empty={m.common.none}
            columns={[{ key: "amount", header: m.dashboard.amount }, { key: "status", header: m.dashboard.statusCol }, { key: "provider", header: "Provider" }, { key: "date", header: m.dashboard.date }]}
            rows={(pay.data?.payments ?? []).map((p) => ({
              amount: formatPrice(p.amount_cents, p.currency, locale),
              status: <Badge tone={p.status === "succeeded" ? "ok" : "danger"}>{p.status}</Badge>,
              provider: p.provider,
              date: formatDate(p.created_at, locale, true),
            }))}
          />
        )}
      </Card>
    </>
  );
}
