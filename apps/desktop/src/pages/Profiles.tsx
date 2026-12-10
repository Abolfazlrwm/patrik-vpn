import { useRef, useState, type ChangeEvent, type DragEvent, type FormEvent } from "react";
import { describeError, type ProfileInfo } from "@patrik/api-client";
import { fill, messages } from "@patrik/i18n";
import { Alert, Badge, Button, Card, ConfirmDialog, EmptyState, Field, Input, TextArea, useToast } from "@patrik/ui";
import { daemonApi } from "../lib/native";
import type { UiSettings } from "../lib/settings";
import type { Vpn } from "../lib/useVpn";

/** WireGuard files are a few hundred bytes; the daemon accepts at most 64 KiB. */
const MAX_FILE_BYTES = 64 * 1024;

export function ProfilesPage({ vpn, settings, update, onChosen }: {
  vpn: Vpn;
  settings: UiSettings;
  update: (p: Partial<UiSettings>) => void;
  onChosen: () => void;
}) {
  const m = messages(settings.locale);
  const toast = useToast();
  const fileInput = useRef<HTMLInputElement>(null);
  const [name, setName] = useState("");
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [toDelete, setToDelete] = useState<ProfileInfo | null>(null);
  const [deleting, setDeleting] = useState(false);
  const activeId = vpn.status?.state !== "disconnected" ? vpn.status?.hops?.[0]?.server_id?.replace(/^profile-/, "") : undefined;

  const [dragging, setDragging] = useState(false);

  async function onFile(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (file) await readFile(file);
  }

  async function onDrop(e: DragEvent<HTMLDivElement>) {
    e.preventDefault();
    setDragging(false);
    const file = e.dataTransfer.files?.[0];
    if (file) await readFile(file);
  }

  async function readFile(file: File) {
    if (file.size > MAX_FILE_BYTES) {
      setError(m.profiles.fileTooLarge);
      return;
    }
    setError(null);
    setText(await file.text());
    if (!name) setName(file.name.replace(/\.conf$/i, "").slice(0, 64));
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!text.trim()) {
      setError(m.common.required);
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const p = await daemonApi.importProfile(text, name.trim());
      // The configuration (with its private key) is not kept in the UI.
      setText("");
      setName("");
      await vpn.reloadProfiles();
      update({ selectedProfile: p.id });
      toast("ok", m.profiles.imported);
    } catch (err) {
      setError(describeError(err));
    } finally {
      setBusy(false);
    }
  }

  async function confirmDelete() {
    if (!toDelete) return;
    setDeleting(true);
    try {
      await daemonApi.deleteProfile(toDelete.id);
      if (settings.selectedProfile === toDelete.id) update({ selectedProfile: null });
      await vpn.reloadProfiles();
      setToDelete(null);
    } catch (err) {
      toast("danger", describeError(err));
    } finally {
      setDeleting(false);
    }
  }

  const selected = settings.selectedProfile ?? (vpn.profiles.length === 1 ? vpn.profiles[0]!.id : null);

  return (
    <div className="mx-auto flex max-w-2xl flex-col gap-5">
      <h1 className="text-lg font-semibold">{m.profiles.title}</h1>
      {vpn.profiles.length === 0 ? (
        <EmptyState title={m.profiles.empty} description={m.profiles.emptyHint} />
      ) : (
        <ul className="flex flex-col gap-3" aria-label={m.profiles.title}>
          {vpn.profiles.map((p) => (
            <li key={p.id}>
              <Card>
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0">
                    <p className="font-medium">
                      {p.name} {selected === p.id && <Badge tone="brand">{m.profiles.selected}</Badge>}
                    </p>
                    <p className="text-xs text-muted">
                      {m.profiles.endpoint}: <span dir="ltr">{p.endpoint}</span> · {m.profiles.address}:{" "}
                      <span dir="ltr">{p.addresses.join(", ")}</span>
                    </p>
                    <p className="text-xs text-muted">
                      {p.full_tunnel ? m.profiles.fullTunnel : m.profiles.partialTunnel}
                      {p.has_preshared_key ? ` · ${m.profiles.psk} ✓` : ""}
                      {p.dns.length ? <> · DNS <span dir="ltr">{p.dns.join(", ")}</span></> : null}
                    </p>
                  </div>
                  <div className="flex gap-2">
                    {selected !== p.id && (
                      <Button size="sm" variant="secondary" onClick={() => {
                        update({ selectedProfile: p.id });
                        onChosen();
                      }}>
                        {m.profiles.select}
                      </Button>
                    )}
                    <Button size="sm" variant="ghost" disabled={activeId === p.id} onClick={() => setToDelete(p)}>
                      {m.profiles.delete}
                    </Button>
                  </div>
                </div>
                {p.dns.length === 0 && <div className="mt-2"><Alert tone="warn">{m.profiles.noDns}</Alert></div>}
                {p.ignored.length > 0 && (
                  <p className="mt-2 text-xs text-muted">{fill(m.profiles.ignored, { list: p.ignored.join(", ") })}</p>
                )}
              </Card>
            </li>
          ))}
        </ul>
      )}

      <Card title={m.profiles.import}>
        <div
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={onDrop}
          className={`rounded-xl transition-colors ${dragging ? "outline-2 outline-dashed outline-brand bg-brand/5" : ""}`}
        >
        <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
          <p className="text-sm text-muted">{m.profiles.importHint}</p>
          <div>
            <input ref={fileInput} type="file" accept=".conf,text/plain" className="sr-only" tabIndex={-1} aria-hidden="true" onChange={onFile} />
            <Button type="button" variant="secondary" onClick={() => fileInput.current?.click()}>
              {m.profiles.chooseFile}
            </Button>
          </div>
          <Field label={m.profiles.paste} htmlFor="wgconf">
            <TextArea id="wgconf" dir="ltr" rows={8} spellCheck={false} autoComplete="off" value={text}
              placeholder={"[Interface]\nPrivateKey = …\nAddress = 10.8.0.2/24\nDNS = 1.1.1.1\n\n[Peer]\nPublicKey = …\nEndpoint = vpn.example.com:51820\nAllowedIPs = 0.0.0.0/0, ::/0"}
              onChange={(e) => setText(e.target.value)} invalid={!!error} />
          </Field>
          <Field label={m.profiles.name} htmlFor="wgname">
            <Input id="wgname" maxLength={64} value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          {error && <Alert tone="danger">{error}</Alert>}
          <Button type="submit" loading={busy}>{m.profiles.import}</Button>
        </form>
        </div>
      </Card>

      <ConfirmDialog open={!!toDelete} danger busy={deleting} title={m.profiles.delete}
        message={toDelete ? fill(m.profiles.deleteConfirm, { name: toDelete.name }) : ""}
        confirmLabel={m.profiles.delete} cancelLabel={m.common.cancel} onConfirm={confirmDelete} onClose={() => setToDelete(null)} />
    </div>
  );
}
