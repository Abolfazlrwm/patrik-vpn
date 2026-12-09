import { useState } from "react";
import type { Diagnostics } from "@patrik/api-client";
import { formatDate, messages } from "@patrik/i18n";
import { Alert, Badge, Button, Card } from "@patrik/ui";
import { DaemonError, daemonApi } from "../lib/native";
import type { UiSettings } from "../lib/settings";

const tone = { pass: "ok", warn: "warn", fail: "danger", skip: "neutral" } as const;

export function DiagnosticsPage({ settings }: { settings: UiSettings }) {
  const m = messages(settings.locale);
  const [report, setReport] = useState<Diagnostics | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState(false);

  async function run() {
    setBusy(true);
    setError(null);
    try {
      setReport(await daemonApi.diagnostics());
    } catch (e) {
      setError(e instanceof DaemonError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="mx-auto flex max-w-2xl flex-col gap-4">
      <Button loading={busy} onClick={run} className="self-start">
        {m.vpn.runDiagnostics}
      </Button>
      {error && <Alert tone="danger">{error}</Alert>}
      {report && (
        <Card
          title={`${m.vpn.diagnostics} · ${report.platform}`}
          actions={
            <Button size="sm" variant="ghost" onClick={async () => {
              await navigator.clipboard.writeText(JSON.stringify(report, null, 2));
              setCopied(true);
              setTimeout(() => setCopied(false), 2000);
            }}>
              {copied ? m.common.copied : m.common.copy}
            </Button>
          }
        >
          <ul className="flex flex-col gap-2">
            {report.checks.map((c) => (
              <li key={c.id} className="flex items-start justify-between gap-3 rounded-lg border border-border p-3">
                <span>
                  <span className="font-medium">{c.id.replaceAll("_", " ")}</span>
                  <span className="block text-xs text-muted">{c.detail}</span>
                </span>
                <Badge tone={tone[c.status]}>{c.status}</Badge>
              </li>
            ))}
          </ul>
          <p className="mt-3 text-xs text-muted">{formatDate(report.generated_at, settings.locale, true)} · {m.state[report.state]}</p>
        </Card>
      )}
    </div>
  );
}
