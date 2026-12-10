import type { ReactNode } from "react";
import { Wordmark } from "./App";

const REPO = "https://github.com/Abolfazlrwm/patrik-vpn";

const stack: [string, string][] = [
  ["Engine", "Go · wireguard-go · Xray (VLESS/REALITY) · OpenVPN"],
  ["Desktop", "Tauri 2 · React · Rust · privileged Windows service"],
  ["Mobile", "Kotlin · Jetpack Compose · VpnService"],
  ["Backend", "Go API · PostgreSQL · Redis · node agent"],
  ["Server", "One-command WireGuard setup with QR codes"],
];

/** Presentation frame for the browser demo: the real app UI in a window, with context beside it. */
export function DemoShell({ children }: { children: ReactNode }) {
  return (
    <div className="min-h-full bg-bg text-text lg:flex lg:items-center lg:justify-center lg:gap-16 lg:px-10 lg:py-12">
      <aside className="hidden max-w-md lg:block">
        <Wordmark />
        <p className="pv-label mt-10">Interactive demo · v0.1 MVP</p>
        <h1 className="mt-3 text-[2.15rem] font-semibold leading-[1.08] tracking-[-0.03em]">
          A WireGuard client that only says “connected” when it is.
        </h1>
        <p className="mt-5 text-[0.95rem] leading-relaxed text-muted">
          This is the actual PATRIK VPN desktop interface, running in your browser against a simulated
          background service. Connect, switch servers, import a <span className="pv-num text-text">.conf</span>,
          turn on the kill switch, switch to Persian. Nothing on this page leaves your browser.
        </p>
        <dl className="mt-8 border-t border-border">
          {stack.map(([k, v]) => (
            <div key={k} className="grid grid-cols-[6.5rem_1fr] gap-3 border-b border-border py-2.5 text-sm">
              <dt className="pv-label pt-0.5">{k}</dt>
              <dd>{v}</dd>
            </div>
          ))}
        </dl>
        <div className="mt-8 flex items-center gap-6 text-sm">
          <a href={REPO} className="font-medium text-text underline decoration-brand decoration-2 underline-offset-4 hover:text-brand-strong">
            Source on GitHub
          </a>
          <a href={`${REPO}#quick-start-free-own-server`} className="text-muted hover:text-text">
            Run it for real →
          </a>
        </div>
        <p className="mt-10 text-xs leading-relaxed text-muted">
          Demo build: the connection is simulated and throughput figures are generated, not measured.
          The installed app talks to the PatrikVPN service and reports “connected” only after a real
          WireGuard handshake.
        </p>
      </aside>

      <div className="flex h-dvh flex-col lg:h-[780px] lg:w-[460px] lg:overflow-hidden lg:rounded-lg lg:border lg:border-border lg:shadow-[0_30px_80px_-30px_rgba(0,0,0,0.6)]">
        <div className="flex h-8 shrink-0 items-center justify-between border-b border-border bg-surface ps-3 text-xs text-muted">
          <span>PATRIK VPN</span>
          <span className="flex h-full lg:hidden">
            <a href={REPO} className="flex items-center px-3 text-brand-strong">GitHub</a>
          </span>
          <span aria-hidden className="hidden h-full lg:flex">
            <span className="grid w-11 place-items-center">—</span>
            <span className="grid w-11 place-items-center">▢</span>
            <span className="grid w-11 place-items-center">✕</span>
          </span>
        </div>
        <div className="min-h-0 flex-1 overflow-hidden bg-bg">{children}</div>
      </div>
    </div>
  );
}
