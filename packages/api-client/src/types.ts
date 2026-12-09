// Types mirroring the PATRIK VPN API (backend/internal/api/openapi.yaml).

export type ClientKind = "web" | "desktop" | "android" | "admin" | "cli";

export interface ApiErrorBody {
  code: string;
  message: string;
  fields?: Record<string, string>;
}

export interface UserSummary {
  id: string;
  email: string;
  email_verified: boolean;
  mfa_enabled: boolean;
  roles: string[];
  locale: "en" | "fa";
}

export interface AuthResult {
  access_token: string;
  token_type: "Bearer";
  expires_in: number;
  refresh_token?: string;
  session_id: string;
  user: UserSummary;
}

export interface Entitlements {
  plan_id: string;
  plan_name: string;
  tier: "free" | "premium";
  device_limit: number;
  data_limit_bytes: number | null;
  used_bytes: number;
  multihop: boolean;
  obfuscation: boolean;
  active_devices: number;
  period_end: string | null;
  subscription_id: string;
  status: string;
  cancel_at_period_end: boolean;
}

export interface Profile {
  id: string;
  email: string;
  email_verified: boolean;
  mfa_enabled: boolean;
  roles: string[];
  display_name: string;
  locale: "en" | "fa";
  timezone: string;
  analytics_opt_in: boolean;
  marketing_opt_in: boolean;
  connection_history_enabled: boolean;
  created_at: string;
  entitlements: Entitlements;
  current_device_id: string | null;
}

export interface Session {
  id: string;
  client_kind: ClientKind;
  device_id: string | null;
  user_agent: string;
  ip_prefix: string;
  mfa: boolean;
  created_at: string;
  last_used_at: string;
  current: boolean;
}

export interface SecurityEvent {
  id: number;
  kind: string;
  ip_prefix: string;
  user_agent: string;
  metadata: Record<string, unknown>;
  created_at: string;
}

export interface Device {
  id: string;
  name: string;
  platform: "windows" | "macos" | "linux" | "android" | "ios" | "other";
  wg_public_key: string;
  client_version: string;
  created_at: string;
  last_seen_at: string | null;
  key_rotated_at: string | null;
  active_configs: number;
  current: boolean;
}

export interface Connection {
  id: string;
  device_id: string;
  device_name: string;
  server_name: string | null;
  country_code: string | null;
  protocol: string | null;
  connected_at: string;
  disconnected_at: string | null;
  rx_bytes: number;
  tx_bytes: number;
  disconnect_reason: string | null;
}

export interface Server {
  id: string;
  name: string;
  country_code: string;
  city: string;
  region: string;
  tier: "free" | "premium";
  status: "online" | "offline" | "maintenance";
  load_percent: number;
  protocols: string[];
  multihop_entry: boolean;
  multihop_exit: boolean;
  latitude?: number;
  longitude?: number;
  ping?: { host: string; port: number };
}

export interface Protocol {
  id: string;
  name: string;
  description: string;
  requires_obfuscation_plan: boolean;
  enabled: boolean;
}

export interface TunnelConfig {
  config_id: string;
  server_id: string;
  server_name: string;
  country_code: string;
  city: string;
  node_id: string;
  protocol: string;
  interface: { addresses: string[]; dns: string[]; mtu: number };
  peer: { public_key: string; endpoint: string; allowed_ips: string[]; persistent_keepalive: number };
  transport: { type: "udp" | "vless"; vless?: Record<string, unknown> };
  health: { probe_ip: string; dns_probe_name: string };
  issued_at: string;
}

export interface ConfigResponse {
  config: TunnelConfig;
  entry?: TunnelConfig;
  peer_ready: boolean;
}

export interface ScoreBreakdown {
  server_id: string;
  score: number;
  latency: number;
  load: number;
  stability: number;
  geo: number;
  excluded?: string;
}

export interface PrivacySettings {
  kill_switch: boolean;
  allow_lan: boolean;
  dns_mode: "tunnel" | "tunnel_strict";
  block_ipv6_leaks: boolean;
  auto_reconnect: boolean;
  prefer_obfuscation: boolean;
  multihop: boolean;
  key_rotation_hours: number;
  connection_history: boolean;
  connect_on_untrusted_networks: boolean;
  randomize_local_ports: boolean;
}

export interface PrivacyMode {
  id: "standard" | "enhanced" | "maximum";
  name: string;
  description: string;
  settings: PrivacySettings;
}

export interface RoutingPolicy {
  default_allowed_ips: string[];
  lan_ranges: string[];
  never_tunnel: string[];
  privacy_modes: PrivacyMode[];
  split_tunnel: { cidr_max_entries: number; app_based: Record<string, boolean>; notes: Record<string, string> };
  default_mtu: number;
}

export interface Plan {
  id: string;
  name: string;
  tier: "free" | "premium";
  billing_interval: "none" | "month" | "year";
  price_cents: number;
  currency: string;
  device_limit: number;
  monthly_data_limit_bytes: number | null;
  multihop: boolean;
  obfuscation: boolean;
}

export interface Subscription {
  id: string;
  plan_id: string;
  status: string;
  provider: string;
  current_period_start: string;
  current_period_end: string | null;
  cancel_at_period_end: boolean;
  canceled_at: string | null;
  created_at: string;
}

export interface SubscriptionHistoryEntry {
  kind: string;
  from_plan: string | null;
  to_plan: string | null;
  created_at: string;
}

export interface Invoice {
  id: string;
  number: string;
  amount_cents: number;
  currency: string;
  status: string;
  period_start: string | null;
  period_end: string | null;
  hosted_url: string | null;
  issued_at: string;
}

export interface Payment {
  id: string;
  provider: string;
  amount_cents: number;
  currency: string;
  status: string;
  created_at: string;
}

export interface TicketMessage {
  id: string;
  author_kind: "customer" | "staff";
  body: string;
  internal: boolean;
  created_at: string;
}

export interface Ticket {
  id: string;
  number: number;
  user_id: string;
  user_email?: string;
  subject: string;
  status: "open" | "pending" | "resolved" | "closed";
  priority: "low" | "normal" | "high" | "urgent";
  assignee_id: string | null;
  assignee_email?: string | null;
  created_at: string;
  updated_at: string;
  closed_at: string | null;
  messages?: TicketMessage[];
}

export interface Notification {
  id: string;
  kind: string;
  title: string;
  body: string;
  data: Record<string, unknown>;
  read_at: string | null;
  created_at: string;
}

export interface ServiceStatus {
  api: string;
  servers_online: number;
  servers_total: number;
  countries: { country_code: string; online: number; total: number }[];
  checked_at: string;
}

// ---- Admin ----

export interface AdminOverview {
  users_total: number;
  users_new_7d: number;
  active_premium_subscriptions: number;
  active_devices: number;
  devices_seen_24h: number;
  nodes_online: number;
  nodes_offline: number;
  nodes_maintenance: number;
  nodes_pending: number;
  connected_peers: number;
  traffic_24h_rx_bytes: number;
  traffic_24h_tx_bytes: number;
  open_tickets: number;
  failed_logins_24h: number;
  open_alerts: number;
}

export interface Alert {
  id: string;
  kind: string;
  severity: "info" | "warning" | "critical";
  message: string;
  node_id: string | null;
  hostname: string | null;
  created_at: string;
  resolved_at: string | null;
}

export interface AdminUserRow {
  id: string;
  email: string;
  status: "active" | "suspended" | "deleted";
  email_verified: boolean;
  mfa_enabled: boolean;
  plan_id: string | null;
  devices: number;
  roles: string[];
  created_at: string;
  last_login_at: string | null;
}

export interface AdminNode {
  id: string;
  hostname: string;
  public_ipv4: string | null;
  public_ipv6: string | null;
  wg_port: number;
  relay_port: number;
  status: "pending" | "active" | "maintenance" | "disabled";
  enrolled: boolean;
  last_heartbeat_at: string | null;
  agent_version: string;
  load_percent: number;
  cpu_percent: number;
  mem_percent: number;
  active_peers: number;
  capacity: number;
  configured_peers: number;
  peer_version: number;
  applied_version: number;
  tunnel_ipv4_cidr: string;
  tunnel_ipv6_cidr: string | null;
  protocols: { id: string; port: number; enabled: boolean }[];
}

export interface AdminServer {
  id: string;
  name: string;
  country_code: string;
  city: string;
  region: string;
  tier: "free" | "premium";
  status: "active" | "maintenance" | "disabled";
  multihop_entry: boolean;
  multihop_exit: boolean;
  latitude: number | null;
  longitude: number | null;
  created_at: string;
  nodes: AdminNode[];
}

export interface TrafficPoint {
  bucket: string;
  rx_bytes: number;
  tx_bytes: number;
  peak_peers: number;
}

export interface AuditEntry {
  id: number;
  actor_id: string | null;
  actor_email: string;
  actor_roles: string[];
  action: string;
  target_type: string;
  target_id: string;
  metadata: Record<string, unknown>;
  ip_prefix: string;
  created_at: string;
}

export interface FeatureFlag {
  key: string;
  enabled: boolean;
  description: string;
  rollout_percent: number;
  updated_at: string;
}
