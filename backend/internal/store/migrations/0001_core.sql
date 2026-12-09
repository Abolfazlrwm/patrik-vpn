-- PATRIK VPN core schema.
-- Privacy rules enforced by design:
--   * no browsing history, DNS queries or destination addresses are stored;
--   * client addresses are only stored as coarse prefixes (/24, /48);
--   * WireGuard private keys never reach the control plane (public keys only);
--   * secrets that must be recoverable (TOTP seeds) are AES-GCM sealed by the app.

-- ---------------------------------------------------------------- RBAC
CREATE TABLE roles (
    id          text PRIMARY KEY,
    description text NOT NULL
);

CREATE TABLE permissions (
    id          text PRIMARY KEY,
    description text NOT NULL
);

CREATE TABLE role_permissions (
    role_id       text NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    permission_id text NOT NULL REFERENCES permissions(id) ON DELETE CASCADE,
    PRIMARY KEY (role_id, permission_id)
);

-- ---------------------------------------------------------------- Users
CREATE TABLE users (
    id                 uuid PRIMARY KEY,
    email              text NOT NULL CHECK (email = lower(email) AND length(email) <= 254),
    password_hash      text NOT NULL,
    status             text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended', 'deleted')),
    email_verified_at  timestamptz,
    mfa_enabled        boolean NOT NULL DEFAULT false,
    mfa_secret_enc     text,
    mfa_last_step      bigint NOT NULL DEFAULT 0,
    failed_login_count integer NOT NULL DEFAULT 0,
    locked_until       timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    deleted_at         timestamptz
);
CREATE UNIQUE INDEX users_email_key ON users (email);
CREATE INDEX users_created_idx ON users (created_at DESC);
CREATE INDEX users_status_idx ON users (status);

CREATE TABLE user_roles (
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id    text NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    granted_by uuid REFERENCES users(id) ON DELETE SET NULL,
    granted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, role_id)
);

CREATE TABLE user_profiles (
    user_id                    uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    display_name               text NOT NULL DEFAULT '' CHECK (length(display_name) <= 80),
    locale                     text NOT NULL DEFAULT 'en' CHECK (locale IN ('en', 'fa')),
    timezone                   text NOT NULL DEFAULT 'UTC' CHECK (length(timezone) <= 64),
    analytics_opt_in           boolean NOT NULL DEFAULT false,
    marketing_opt_in           boolean NOT NULL DEFAULT false,
    connection_history_enabled boolean NOT NULL DEFAULT false,
    updated_at                 timestamptz NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------- Devices
CREATE TABLE devices (
    id             uuid PRIMARY KEY,
    user_id        uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name           text NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
    platform       text NOT NULL CHECK (platform IN ('windows', 'macos', 'linux', 'android', 'ios', 'other')),
    wg_public_key  text NOT NULL CHECK (length(wg_public_key) = 44),
    client_version text NOT NULL DEFAULT '' CHECK (length(client_version) <= 32),
    created_at     timestamptz NOT NULL DEFAULT now(),
    last_seen_at   timestamptz,
    key_rotated_at timestamptz,
    revoked_at     timestamptz
);
CREATE UNIQUE INDEX devices_wg_key_active ON devices (wg_public_key) WHERE revoked_at IS NULL;
CREATE INDEX devices_user_active_idx ON devices (user_id) WHERE revoked_at IS NULL;

-- ---------------------------------------------------------------- Sessions & tokens
CREATE TABLE sessions (
    id                    uuid PRIMARY KEY,
    user_id               uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    refresh_hash          bytea NOT NULL,
    previous_refresh_hash bytea,
    client_kind           text NOT NULL CHECK (client_kind IN ('web', 'desktop', 'android', 'admin', 'cli')),
    device_id             uuid REFERENCES devices(id) ON DELETE SET NULL,
    user_agent            text NOT NULL DEFAULT '' CHECK (length(user_agent) <= 256),
    ip_prefix             text NOT NULL DEFAULT '',
    mfa_verified          boolean NOT NULL DEFAULT false,
    created_at            timestamptz NOT NULL DEFAULT now(),
    last_used_at          timestamptz NOT NULL DEFAULT now(),
    expires_at            timestamptz NOT NULL,
    revoked_at            timestamptz,
    revoke_reason         text
);
CREATE UNIQUE INDEX sessions_refresh_hash_key ON sessions (refresh_hash);
CREATE INDEX sessions_previous_hash_idx ON sessions (previous_refresh_hash) WHERE previous_refresh_hash IS NOT NULL;
CREATE INDEX sessions_user_active_idx ON sessions (user_id) WHERE revoked_at IS NULL;
CREATE INDEX sessions_expires_idx ON sessions (expires_at);

CREATE TABLE email_tokens (
    id         uuid PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    purpose    text NOT NULL CHECK (purpose IN ('verify_email', 'reset_password')),
    token_hash bytea NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX email_tokens_hash_key ON email_tokens (token_hash);
CREATE INDEX email_tokens_user_idx ON email_tokens (user_id, purpose);

CREATE TABLE mfa_recovery_codes (
    id         uuid PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash  bytea NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mfa_recovery_codes_user_idx ON mfa_recovery_codes (user_id) WHERE used_at IS NULL;

-- ---------------------------------------------------------------- Plans & billing
CREATE TABLE plans (
    id                       text PRIMARY KEY,
    name                     text NOT NULL,
    tier                     text NOT NULL CHECK (tier IN ('free', 'premium')),
    billing_interval         text NOT NULL CHECK (billing_interval IN ('none', 'month', 'year')),
    price_cents              integer NOT NULL CHECK (price_cents >= 0),
    currency                 text NOT NULL DEFAULT 'USD' CHECK (length(currency) = 3),
    device_limit             integer NOT NULL CHECK (device_limit > 0),
    monthly_data_limit_bytes bigint CHECK (monthly_data_limit_bytes IS NULL OR monthly_data_limit_bytes > 0),
    multihop                 boolean NOT NULL DEFAULT false,
    obfuscation              boolean NOT NULL DEFAULT false,
    active                   boolean NOT NULL DEFAULT true,
    sort_order               integer NOT NULL DEFAULT 0
);

CREATE TABLE subscriptions (
    id                       uuid PRIMARY KEY,
    user_id                  uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plan_id                  text NOT NULL REFERENCES plans(id),
    status                   text NOT NULL CHECK (status IN ('active', 'trialing', 'past_due', 'canceled', 'expired')),
    provider                 text NOT NULL DEFAULT 'none',
    provider_customer_id     text,
    provider_subscription_id text,
    current_period_start     timestamptz NOT NULL,
    current_period_end       timestamptz,
    cancel_at_period_end     boolean NOT NULL DEFAULT false,
    canceled_at              timestamptz,
    created_at               timestamptz NOT NULL DEFAULT now(),
    updated_at               timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX subscriptions_one_current ON subscriptions (user_id) WHERE status IN ('active', 'trialing', 'past_due');
CREATE UNIQUE INDEX subscriptions_provider_key ON subscriptions (provider, provider_subscription_id) WHERE provider_subscription_id IS NOT NULL;
CREATE INDEX subscriptions_period_end_idx ON subscriptions (current_period_end) WHERE status IN ('active', 'trialing', 'past_due');

CREATE TABLE subscription_events (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    subscription_id uuid REFERENCES subscriptions(id) ON DELETE CASCADE,
    user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind            text NOT NULL,
    from_plan       text,
    to_plan         text,
    metadata        jsonb NOT NULL DEFAULT '{}',
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX subscription_events_user_idx ON subscription_events (user_id, created_at DESC);

CREATE TABLE payments (
    id                  uuid PRIMARY KEY,
    user_id             uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    subscription_id     uuid REFERENCES subscriptions(id) ON DELETE SET NULL,
    provider            text NOT NULL,
    provider_payment_id text NOT NULL,
    amount_cents        integer NOT NULL CHECK (amount_cents >= 0),
    currency            text NOT NULL,
    status              text NOT NULL CHECK (status IN ('pending', 'succeeded', 'failed', 'refunded')),
    created_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (provider, provider_payment_id)
);
CREATE INDEX payments_user_idx ON payments (user_id, created_at DESC);

CREATE TABLE invoices (
-- (invoice numbers come from invoice_number_seq, created below)
    id           uuid PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    payment_id   uuid REFERENCES payments(id) ON DELETE SET NULL,
    number       text NOT NULL UNIQUE,
    amount_cents integer NOT NULL CHECK (amount_cents >= 0),
    currency     text NOT NULL,
    status       text NOT NULL CHECK (status IN ('draft', 'open', 'paid', 'void', 'uncollectible')),
    period_start timestamptz,
    period_end   timestamptz,
    hosted_url   text,
    issued_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX invoices_user_idx ON invoices (user_id, issued_at DESC);
CREATE SEQUENCE invoice_number_seq;

CREATE TABLE webhook_events (
    provider    text NOT NULL,
    event_id    text NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, event_id)
);

-- ---------------------------------------------------------------- VPN infrastructure
CREATE TABLE vpn_protocols (
    id                   text PRIMARY KEY,
    name                 text NOT NULL,
    description          text NOT NULL,
    requires_obfuscation boolean NOT NULL DEFAULT false,
    enabled              boolean NOT NULL DEFAULT true,
    sort_order           integer NOT NULL DEFAULT 0
);

CREATE TABLE vpn_servers (
    id             uuid PRIMARY KEY,
    name           text NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
    country_code   text NOT NULL CHECK (country_code ~ '^[A-Z]{2}$'),
    city           text NOT NULL CHECK (length(city) BETWEEN 1 AND 64),
    region         text NOT NULL DEFAULT '' CHECK (length(region) <= 32),
    latitude       double precision CHECK (latitude BETWEEN -90 AND 90),
    longitude      double precision CHECK (longitude BETWEEN -180 AND 180),
    tier           text NOT NULL DEFAULT 'premium' CHECK (tier IN ('free', 'premium')),
    status         text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'maintenance', 'disabled')),
    multihop_entry boolean NOT NULL DEFAULT false,
    multihop_exit  boolean NOT NULL DEFAULT true,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX vpn_servers_country_idx ON vpn_servers (country_code);

CREATE TABLE vpn_nodes (
    id                    uuid PRIMARY KEY,
    server_id             uuid NOT NULL REFERENCES vpn_servers(id) ON DELETE CASCADE,
    hostname              text NOT NULL UNIQUE CHECK (length(hostname) BETWEEN 1 AND 253),
    public_ipv4           inet,
    public_ipv6           inet,
    wg_port               integer NOT NULL DEFAULT 51820 CHECK (wg_port BETWEEN 1 AND 65535),
    ping_port             integer CHECK (ping_port BETWEEN 1 AND 65535),
    -- UDP port that multi-hop ENTRY nodes expose on their tunnel gateway address
    -- to relay inner WireGuard packets to this node (as EXIT).
    relay_port            integer NOT NULL UNIQUE CHECK (relay_port BETWEEN 1024 AND 65535),
    wg_public_key         text CHECK (wg_public_key IS NULL OR length(wg_public_key) = 44),
    tunnel_ipv4_cidr      cidr NOT NULL,
    tunnel_ipv6_cidr      cidr,
    capacity              integer NOT NULL DEFAULT 1000 CHECK (capacity > 0),
    status                text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'active', 'maintenance', 'disabled')),
    enrollment_token_hash bytea,
    enrollment_expires_at timestamptz,
    credential_hash       bytea,
    peer_version          bigint NOT NULL DEFAULT 1,
    applied_version       bigint NOT NULL DEFAULT 0,
    last_heartbeat_at     timestamptz,
    agent_version         text NOT NULL DEFAULT '',
    load_percent          real NOT NULL DEFAULT 0,
    cpu_percent           real NOT NULL DEFAULT 0,
    mem_percent           real NOT NULL DEFAULT 0,
    active_peers          integer NOT NULL DEFAULT 0,
    rx_bytes_total        bigint NOT NULL DEFAULT 0,
    tx_bytes_total        bigint NOT NULL DEFAULT 0,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    CHECK (family(tunnel_ipv4_cidr) = 4),
    CHECK (tunnel_ipv6_cidr IS NULL OR family(tunnel_ipv6_cidr) = 6)
);
CREATE INDEX vpn_nodes_server_idx ON vpn_nodes (server_id);
CREATE UNIQUE INDEX vpn_nodes_credential_key ON vpn_nodes (credential_hash) WHERE credential_hash IS NOT NULL;
CREATE UNIQUE INDEX vpn_nodes_enrollment_key ON vpn_nodes (enrollment_token_hash) WHERE enrollment_token_hash IS NOT NULL;

CREATE TABLE vpn_node_protocols (
    node_id     uuid NOT NULL REFERENCES vpn_nodes(id) ON DELETE CASCADE,
    protocol_id text NOT NULL REFERENCES vpn_protocols(id),
    port        integer NOT NULL CHECK (port BETWEEN 1 AND 65535),
    params      jsonb NOT NULL DEFAULT '{}', -- PUBLIC parameters only
    enabled     boolean NOT NULL DEFAULT true,
    PRIMARY KEY (node_id, protocol_id)
);

CREATE TABLE vpn_configurations (
    id                uuid PRIMARY KEY,
    device_id         uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    node_id           uuid NOT NULL REFERENCES vpn_nodes(id) ON DELETE CASCADE,
    protocol_id       text NOT NULL REFERENCES vpn_protocols(id),
    wg_public_key     text NOT NULL CHECK (length(wg_public_key) = 44),
    tunnel_ipv4       inet NOT NULL,
    tunnel_ipv6       inet,
    created_at        timestamptz NOT NULL DEFAULT now(),
    last_handshake_at timestamptz,
    revoked_at        timestamptz,
    revoke_reason     text
);
CREATE UNIQUE INDEX vpn_configurations_ip_active ON vpn_configurations (node_id, tunnel_ipv4) WHERE revoked_at IS NULL;
CREATE UNIQUE INDEX vpn_configurations_device_node_active ON vpn_configurations (device_id, node_id) WHERE revoked_at IS NULL;
CREATE INDEX vpn_configurations_node_active_idx ON vpn_configurations (node_id) WHERE revoked_at IS NULL;

CREATE TABLE peer_counters (
    config_id  uuid PRIMARY KEY REFERENCES vpn_configurations(id) ON DELETE CASCADE,
    rx_bytes   bigint NOT NULL DEFAULT 0,
    tx_bytes   bigint NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Client-reported connection sessions; only recorded when the user opted in.
CREATE TABLE device_connections (
    id                uuid PRIMARY KEY,
    device_id         uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    user_id           uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    server_id         uuid REFERENCES vpn_servers(id) ON DELETE SET NULL,
    protocol_id       text,
    connected_at      timestamptz NOT NULL,
    disconnected_at   timestamptz,
    rx_bytes          bigint NOT NULL DEFAULT 0,
    tx_bytes          bigint NOT NULL DEFAULT 0,
    disconnect_reason text
);
CREATE INDEX device_connections_user_idx ON device_connections (user_id, connected_at DESC);
CREATE INDEX device_connections_connected_idx ON device_connections (connected_at);

-- Aggregated hourly node traffic (no per-user or destination data).
CREATE TABLE traffic_statistics (
    node_id      uuid NOT NULL REFERENCES vpn_nodes(id) ON DELETE CASCADE,
    bucket_start timestamptz NOT NULL,
    rx_bytes     bigint NOT NULL DEFAULT 0,
    tx_bytes     bigint NOT NULL DEFAULT 0,
    peak_peers   integer NOT NULL DEFAULT 0,
    PRIMARY KEY (node_id, bucket_start)
);

-- Monthly per-user byte totals, needed to enforce plan data limits.
CREATE TABLE user_usage (
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    period_start date NOT NULL,
    rx_bytes     bigint NOT NULL DEFAULT 0,
    tx_bytes     bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, period_start)
);

-- ---------------------------------------------------------------- Support
CREATE TABLE support_tickets (
    id          uuid PRIMARY KEY,
    number      bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    subject     text NOT NULL CHECK (length(subject) BETWEEN 3 AND 160),
    status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'pending', 'resolved', 'closed')),
    priority    text NOT NULL DEFAULT 'normal' CHECK (priority IN ('low', 'normal', 'high', 'urgent')),
    assignee_id uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    closed_at   timestamptz
);
CREATE INDEX support_tickets_user_idx ON support_tickets (user_id, created_at DESC);
CREATE INDEX support_tickets_status_idx ON support_tickets (status, priority, updated_at DESC);

CREATE TABLE support_messages (
    id          uuid PRIMARY KEY,
    ticket_id   uuid NOT NULL REFERENCES support_tickets(id) ON DELETE CASCADE,
    author_id   uuid REFERENCES users(id) ON DELETE SET NULL,
    author_kind text NOT NULL CHECK (author_kind IN ('customer', 'staff')),
    body        text NOT NULL CHECK (length(body) BETWEEN 1 AND 10000),
    internal    boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX support_messages_ticket_idx ON support_messages (ticket_id, created_at);

-- ---------------------------------------------------------------- Notifications, security, audit
CREATE TABLE notifications (
    id         uuid PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind       text NOT NULL,
    title      text NOT NULL,
    body       text NOT NULL,
    data       jsonb NOT NULL DEFAULT '{}',
    read_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX notifications_user_idx ON notifications (user_id, created_at DESC);

CREATE TABLE security_events (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    uuid REFERENCES users(id) ON DELETE CASCADE,
    kind       text NOT NULL,
    ip_prefix  text NOT NULL DEFAULT '',
    user_agent text NOT NULL DEFAULT '',
    metadata   jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX security_events_user_idx ON security_events (user_id, created_at DESC);
CREATE INDEX security_events_kind_idx ON security_events (kind, created_at DESC);

CREATE TABLE audit_logs (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_id     uuid REFERENCES users(id) ON DELETE SET NULL,
    actor_email  text NOT NULL DEFAULT '',
    actor_roles  text[] NOT NULL DEFAULT '{}',
    action       text NOT NULL,
    target_type  text NOT NULL DEFAULT '',
    target_id    text NOT NULL DEFAULT '',
    metadata     jsonb NOT NULL DEFAULT '{}',
    ip_prefix    text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_created_idx ON audit_logs (created_at DESC);
CREATE INDEX audit_logs_actor_idx ON audit_logs (actor_id, created_at DESC);

-- audit_logs is append-only. Deletion is only possible for rows older than the
-- retention window and only inside a transaction that sets patrik.audit_retention.
CREATE FUNCTION audit_logs_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE'
       AND current_setting('patrik.audit_retention', true) = 'on'
       AND OLD.created_at < now() - interval '30 days' THEN
        RETURN OLD;
    END IF;
    RAISE EXCEPTION 'audit_logs is append-only';
END
$$;
CREATE TRIGGER audit_logs_append_only BEFORE UPDATE OR DELETE ON audit_logs
    FOR EACH ROW EXECUTE FUNCTION audit_logs_guard();

CREATE TABLE alerts (
    id          uuid PRIMARY KEY,
    kind        text NOT NULL,
    severity    text NOT NULL CHECK (severity IN ('info', 'warning', 'critical')),
    node_id     uuid REFERENCES vpn_nodes(id) ON DELETE CASCADE,
    message     text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz
);
CREATE UNIQUE INDEX alerts_open_key ON alerts (kind, node_id) WHERE resolved_at IS NULL;
CREATE INDEX alerts_created_idx ON alerts (created_at DESC);

CREATE TABLE feature_flags (
    key             text PRIMARY KEY CHECK (key ~ '^[a-z0-9_.]{2,64}$'),
    enabled         boolean NOT NULL DEFAULT false,
    description     text NOT NULL DEFAULT '',
    rollout_percent integer NOT NULL DEFAULT 100 CHECK (rollout_percent BETWEEN 0 AND 100),
    updated_by      uuid REFERENCES users(id) ON DELETE SET NULL,
    updated_at      timestamptz NOT NULL DEFAULT now()
);
