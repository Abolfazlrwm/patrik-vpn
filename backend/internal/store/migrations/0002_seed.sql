-- Reference data. Plan prices are placeholders that the operator must set
-- before launch (see DEPLOYMENT.md); they are served to clients from this table.

INSERT INTO roles (id, description) VALUES
    ('super_admin',     'Full access including role management'),
    ('admin',           'Administration of users, servers, support and security'),
    ('support_agent',   'Customer support: users (read), devices, tickets'),
    ('infra_operator',  'VPN infrastructure: servers, nodes, traffic'),
    ('analyst',         'Read-only aggregated analytics');

INSERT INTO permissions (id, description) VALUES
    ('overview.read',  'View admin overview'),
    ('users.read',     'View user accounts'),
    ('users.write',    'Suspend/unsuspend users and manage subscriptions'),
    ('users.roles',    'Grant or revoke administrative roles'),
    ('devices.revoke', 'Revoke user devices'),
    ('security.read',  'View security events and failed logins'),
    ('audit.read',     'View the administrative audit log'),
    ('servers.read',   'View servers and nodes'),
    ('servers.write',  'Create, edit and remove servers and nodes'),
    ('traffic.read',   'View aggregated traffic statistics'),
    ('tickets.read',   'View support tickets'),
    ('tickets.write',  'Respond to, assign and update support tickets'),
    ('flags.read',     'View feature flags'),
    ('flags.write',    'Change feature flags');

INSERT INTO role_permissions (role_id, permission_id)
SELECT 'super_admin', id FROM permissions;

INSERT INTO role_permissions (role_id, permission_id)
SELECT 'admin', id FROM permissions WHERE id <> 'users.roles';

INSERT INTO role_permissions (role_id, permission_id) VALUES
    ('support_agent', 'overview.read'),
    ('support_agent', 'users.read'),
    ('support_agent', 'devices.revoke'),
    ('support_agent', 'security.read'),
    ('support_agent', 'tickets.read'),
    ('support_agent', 'tickets.write'),
    ('infra_operator', 'overview.read'),
    ('infra_operator', 'servers.read'),
    ('infra_operator', 'servers.write'),
    ('infra_operator', 'traffic.read'),
    ('analyst', 'overview.read'),
    ('analyst', 'servers.read'),
    ('analyst', 'traffic.read');

INSERT INTO plans (id, name, tier, billing_interval, price_cents, currency, device_limit,
                   monthly_data_limit_bytes, multihop, obfuscation, sort_order) VALUES
    ('free',            'Free',            'free',    'none',  0,    'USD', 1,  10737418240, false, false, 0),
    ('premium_monthly', 'Premium Monthly', 'premium', 'month', 999,  'USD', 10, NULL,        true,  true,  1),
    ('premium_annual',  'Premium Annual',  'premium', 'year',  7188, 'USD', 10, NULL,        true,  true,  2);

INSERT INTO vpn_protocols (id, name, description, requires_obfuscation, sort_order) VALUES
    ('wireguard',               'WireGuard',                 'WireGuard over UDP (fastest).', false, 0),
    ('wireguard-vless-reality', 'WireGuard over VLESS+REALITY', 'WireGuard carried inside an Xray VLESS stream with REALITY TLS camouflage, for restrictive networks.', true, 1),
    ('wireguard-vless-tls',     'WireGuard over VLESS+TLS',  'WireGuard carried inside an Xray VLESS stream over standard TLS.', true, 2),
    ('wireguard-vless-ws',      'WireGuard over VLESS+WebSocket', 'WireGuard carried inside VLESS over TLS WebSocket (CDN-compatible).', true, 3),
    ('openvpn-udp',             'OpenVPN (UDP)',             'OpenVPN via the external OpenVPN client (configuration import).', false, 4),
    ('openvpn-tcp',             'OpenVPN (TCP)',             'OpenVPN over TCP via the external OpenVPN client (configuration import).', false, 5);

INSERT INTO feature_flags (key, enabled, description) VALUES
    ('signup.enabled', true,  'Allow new account registrations'),
    ('multihop.enabled', true, 'Offer multi-hop connections to eligible plans'),
    ('obfuscation.enabled', true, 'Offer VLESS-based obfuscated transports to eligible plans'),
    ('maintenance.banner', false, 'Show a maintenance banner in clients');
