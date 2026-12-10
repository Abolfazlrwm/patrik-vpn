// Types of the local desktop daemon API (networking/daemon).
import type { TunnelConfig } from "./types";

export type EngineState = "disconnected" | "connecting" | "connected" | "reconnecting" | "disconnecting" | "error";

export interface Hop {
  role: "single" | "entry" | "exit";
  server_id: string;
  server_name: string;
  country_code: string;
  protocol: string;
  transport: string;
}

export interface EngineStats {
  rx_bytes: number;
  tx_bytes: number;
  rx_bytes_per_sec: number;
  tx_bytes_per_sec: number;
  session_seconds: number;
  last_handshake?: string;
  handshake_age_seconds?: number;
  source: string;
}

export interface DaemonStatus {
  state: EngineState;
  since: string;
  hops: Hop[] | null;
  multihop: boolean;
  addresses: string[] | null;
  dns: string[] | null;
  kill_switch_active: boolean;
  last_handshake?: string;
  reconnect_attempt: number;
  error?: { code: string; message: string };
  config_id?: string;
  stats: EngineStats;
  blocked_after_unexpected_exit: boolean;
  settings: DaemonSettings;
}

export interface DaemonSettings {
  auto_connect: boolean;
  always_require_vpn: boolean;
}

export interface ConnectSettings {
  kill_switch: boolean;
  allow_lan: boolean;
  dns_mode: "tunnel" | "tunnel_strict";
  block_ipv6_leaks: boolean;
  auto_reconnect: boolean;
  split_tunnel: { mode: "off" | "exclude" | "include"; cidrs: string[] };
  mtu: number;
}

export interface Candidate {
  config: TunnelConfig;
  entry?: TunnelConfig;
}

export interface Capabilities {
  version: string;
  platform: string;
  capabilities: {
    kill_switch: boolean;
    strict_dns: boolean;
    dns_control: boolean;
    ipv6: boolean;
    app_split_tunnel: boolean;
    cidr_split_tunnel: boolean;
    requires_admin: boolean;
  };
  xray_available: boolean;
  system_wide: boolean;
}

/** An imported WireGuard configuration (public view; keys stay in the daemon). */
export interface ProfileInfo {
  id: string;
  name: string;
  endpoint: string;
  addresses: string[];
  dns: string[];
  allowed_ips: string[];
  full_tunnel: boolean;
  public_key: string;
  has_preshared_key: boolean;
  ignored: string[];
  imported_at: string;
}

export interface DiagnosticCheck {
  id: string;
  status: "pass" | "warn" | "fail" | "skip";
  detail: string;
}

export interface Diagnostics {
  generated_at: string;
  platform: string;
  state: EngineState;
  checks: DiagnosticCheck[];
}

export interface LatencyResult {
  server_id: string;
  rtt_ms: number | null;
  failed: boolean;
  error?: string;
}
