// Package app is the composition root: it assembles every service from
// configuration. Both the API binary and the end-to-end tests use it, so tests
// exercise the production wiring.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"

	"github.com/patrikvpn/patrik-vpn/backend/internal/account"
	"github.com/patrikvpn/patrik-vpn/backend/internal/admin"
	"github.com/patrikvpn/patrik-vpn/backend/internal/api"
	"github.com/patrikvpn/patrik-vpn/backend/internal/auth"
	"github.com/patrikvpn/patrik-vpn/backend/internal/billing"
	"github.com/patrikvpn/patrik-vpn/backend/internal/broker"
	"github.com/patrikvpn/patrik-vpn/backend/internal/config"
	"github.com/patrikvpn/patrik-vpn/backend/internal/devices"
	"github.com/patrikvpn/patrik-vpn/backend/internal/nodes"
	"github.com/patrikvpn/patrik-vpn/backend/internal/notify"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/netutil"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/ratelimit"
	"github.com/patrikvpn/patrik-vpn/backend/internal/platform/secretbox"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
	"github.com/patrikvpn/patrik-vpn/backend/internal/vpn"
	"github.com/patrikvpn/patrik-vpn/backend/internal/workers"
)

// Options customize the build (mainly for tests).
type Options struct {
	Mailer              notify.Mailer // overrides SMTP/log mailer
	AllowPrivateNodeIPs bool          // local labs and tests only
	PeerReadyTimeout    time.Duration
	LongPollMaxWait     time.Duration
	AdminRequireMFA     *bool
}

// App holds the assembled application.
type App struct {
	Cfg      *config.Config
	Pool     *pgxpool.Pool
	Redis    redis.UniversalClient
	Handler  http.Handler
	Mux      *http.ServeMux
	Metrics  http.Handler
	Auth     *auth.Service
	Billing  *billing.Service
	Peers    *vpn.Peers
	Registry *prometheus.Registry
	runner   *workers.Runner
	cancel   context.CancelFunc
}

// Build assembles the application.
func Build(ctx context.Context, cfg *config.Config, opts Options) (*App, error) {
	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	a := &App{Cfg: cfg, Pool: pool}
	bgCtx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	fail := func(err error) (*App, error) {
		a.Close()
		return nil, err
	}
	if cfg.AutoMigrate {
		if _, err := store.Migrate(ctx, pool); err != nil {
			return fail(err)
		}
	}

	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	a.Registry = reg
	a.Metrics = promhttp.HandlerFor(reg, promhttp.HandlerOpts{})

	var limiter ratelimit.Limiter = ratelimit.NewMemory()
	var brk broker.Broker = broker.NewMemory()
	if cfg.RedisURL != "" {
		ropts, err := redis.ParseURL(cfg.RedisURL)
		if err != nil {
			return fail(fmt.Errorf("redis url: %w", err))
		}
		a.Redis = redis.NewClient(ropts)
		if err := a.Redis.Ping(ctx).Err(); err != nil {
			return fail(fmt.Errorf("redis ping: %w", err))
		}
		limiter = ratelimit.NewRedis(a.Redis)
		brk = broker.NewRedis(bgCtx, a.Redis)
	}

	box, err := secretbox.New(cfg.DataKeys, cfg.DataActiveKey)
	if err != nil {
		return fail(err)
	}
	issuer, err := auth.NewTokenIssuer(cfg.JWTKeys, cfg.JWTActiveKID, cfg.JWTIssuer, cfg.AccessTokenTTL)
	if err != nil {
		return fail(err)
	}
	mailer := opts.Mailer
	if mailer == nil {
		if cfg.SMTPHost != "" {
			mailer = &notify.SMTPMailer{Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.SMTPFrom}
		} else {
			mailer = &notify.LogMailer{Logger: slog.Default()}
		}
	}
	adminMFA := cfg.IsProduction()
	if opts.AdminRequireMFA != nil {
		adminMFA = *opts.AdminRequireMFA
	}
	a.Auth = auth.NewService(pool, issuer, box, mailer, auth.Options{
		RefreshTTL: cfg.RefreshTokenTTL, RequireEmailVerification: cfg.RequireEmailVerification,
		AdminRequireMFA: adminMFA, WebBaseURL: cfg.WebBaseURL,
	})

	var provider billing.Provider = billing.Sandbox{}
	if cfg.PaymentProvider == "stripe" {
		provider = &billing.Stripe{SecretKey: cfg.StripeSecretKey, WebhookSecret: cfg.StripeWebhookSecret, Prices: cfg.StripePrices}
	}
	a.Peers = &vpn.Peers{Broker: brk}
	catalog := &vpn.Catalog{Pool: pool, OfflineAfter: cfg.NodeOfflineAfter, TTL: 5 * time.Second}
	a.Billing = &billing.Service{Pool: pool, Provider: provider, Peers: a.Peers, WebBaseURL: cfg.WebBaseURL}
	peerReady := opts.PeerReadyTimeout
	if peerReady == 0 {
		peerReady = 3 * time.Second
	}
	vpnSvc := &vpn.Service{Pool: pool, Peers: a.Peers, Catalog: catalog, Principals: a.Auth,
		RequireEmailVerification: cfg.RequireEmailVerification, OfflineAfter: cfg.NodeOfflineAfter, PeerReadyTimeout: peerReady}

	clientEvents := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "patrik_client_events_total",
		Help: "Client-reported connection events (aggregate, no identifiers)."}, []string{"event", "code"})
	jobRuns := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "patrik_job_runs_total", Help: "Background job runs."}, []string{"job", "result"})
	reg.MustRegister(clientEvents, jobRuns, newDBCollector(pool), newFleetCollector(pool, cfg.NodeOfflineAfter))

	handler, mux := api.NewHandler(api.Deps{
		Pool: pool, Redis: a.Redis, Auth: a.Auth, Limiter: limiter, VPN: vpnSvc, Billing: a.Billing,
		Cookie:  auth.CookieConfig{Secure: cfg.CookieSecure, Domain: cfg.CookieDomain},
		Nodes:   &nodes.Handler{Pool: pool, Broker: brk, Peers: a.Peers, MaxWait: opts.LongPollMaxWait},
		Devices: &devices.Handler{Pool: pool, Peers: a.Peers, Sessions: a.Auth, ClientEvents: clientEvents},
		Admin: &admin.Handler{Pool: pool, Auth: a.Auth, Peers: a.Peers, Catalog: catalog, Billing: a.Billing,
			AllowPrivateNodeIPs: opts.AllowPrivateNodeIPs && !cfg.IsProduction()},
		Account:     &account.Handler{Pool: pool, Auth: a.Auth, Peers: a.Peers, Billing: a.Billing},
		Metrics:     api.NewMetrics(reg),
		IPResolver:  netutil.ClientIPResolver{Trusted: cfg.TrustedProxies},
		CORSOrigins: cfg.CORSOrigins,
		HSTS:        cfg.IsProduction() || cfg.Env == config.EnvStaging,
	})
	a.Handler, a.Mux = handler, mux
	a.runner = &workers.Runner{Pool: pool, Metrics: jobRuns, Jobs: workers.DefaultJobs(workers.Deps{
		Pool: pool, Peers: a.Peers, Billing: a.Billing, NodeOfflineAfter: cfg.NodeOfflineAfter,
		ConnectionHistoryRetention: cfg.ConnectionHistoryRetention, SecurityEventRetention: cfg.SecurityEventRetention,
		AuditLogRetention: cfg.AuditLogRetention, PeerIdleRevokeAfter: cfg.PeerIdleRevokeAfter,
	})}
	if cfg.RunWorkers {
		a.runner.Start(bgCtx)
	}
	return a, nil
}

// Close releases resources.
func (a *App) Close() {
	if a.cancel != nil {
		a.cancel()
	}
	if a.Redis != nil {
		_ = a.Redis.Close()
	}
	if a.Pool != nil {
		a.Pool.Close()
	}
}

// dbCollector exposes connection-pool statistics.
type dbCollector struct {
	pool        *pgxpool.Pool
	acquired    *prometheus.Desc
	idle        *prometheus.Desc
	total       *prometheus.Desc
	waitSeconds *prometheus.Desc
}

func newDBCollector(pool *pgxpool.Pool) *dbCollector {
	return &dbCollector{pool: pool,
		acquired:    prometheus.NewDesc("patrik_db_pool_acquired_conns", "Connections in use.", nil, nil),
		idle:        prometheus.NewDesc("patrik_db_pool_idle_conns", "Idle connections.", nil, nil),
		total:       prometheus.NewDesc("patrik_db_pool_total_conns", "Total connections.", nil, nil),
		waitSeconds: prometheus.NewDesc("patrik_db_pool_acquire_wait_seconds_total", "Cumulative time waiting for a connection.", nil, nil),
	}
}

func (c *dbCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.acquired
	ch <- c.idle
	ch <- c.total
	ch <- c.waitSeconds
}

func (c *dbCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.pool.Stat()
	ch <- prometheus.MustNewConstMetric(c.acquired, prometheus.GaugeValue, float64(s.AcquiredConns()))
	ch <- prometheus.MustNewConstMetric(c.idle, prometheus.GaugeValue, float64(s.IdleConns()))
	ch <- prometheus.MustNewConstMetric(c.total, prometheus.GaugeValue, float64(s.TotalConns()))
	ch <- prometheus.MustNewConstMetric(c.waitSeconds, prometheus.CounterValue, s.AcquireDuration().Seconds())
}

// fleetCollector exposes VPN fleet health computed from the database at scrape time.
type fleetCollector struct {
	pool         *pgxpool.Pool
	offlineAfter time.Duration
	nodes        *prometheus.Desc
	peers        *prometheus.Desc
	capacity     *prometheus.Desc
}

func newFleetCollector(pool *pgxpool.Pool, offlineAfter time.Duration) *fleetCollector {
	return &fleetCollector{pool: pool, offlineAfter: offlineAfter,
		nodes:    prometheus.NewDesc("patrik_vpn_nodes", "VPN nodes by state.", []string{"state"}, nil),
		peers:    prometheus.NewDesc("patrik_vpn_connected_peers", "Peers with a handshake in the last 3 minutes (online nodes).", nil, nil),
		capacity: prometheus.NewDesc("patrik_vpn_capacity", "Configured peer capacity of online nodes.", nil, nil),
	}
}

func (c *fleetCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.nodes
	ch <- c.peers
	ch <- c.capacity
}

func (c *fleetCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var online, offline, maintenance, pending, peers, capacity float64
	err := c.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE status = 'active' AND last_heartbeat_at > now() - make_interval(secs => $1)),
		count(*) FILTER (WHERE status = 'active' AND (last_heartbeat_at IS NULL OR last_heartbeat_at <= now() - make_interval(secs => $1))),
		count(*) FILTER (WHERE status = 'maintenance'),
		count(*) FILTER (WHERE status = 'pending'),
		coalesce(sum(active_peers) FILTER (WHERE status = 'active' AND last_heartbeat_at > now() - make_interval(secs => $1)), 0),
		coalesce(sum(capacity) FILTER (WHERE status = 'active' AND last_heartbeat_at > now() - make_interval(secs => $1)), 0)
		FROM vpn_nodes`, c.offlineAfter.Seconds()).Scan(&online, &offline, &maintenance, &pending, &peers, &capacity)
	if err != nil {
		return
	}
	for state, v := range map[string]float64{"online": online, "offline": offline, "maintenance": maintenance, "pending": pending} {
		ch <- prometheus.MustNewConstMetric(c.nodes, prometheus.GaugeValue, v, state)
	}
	ch <- prometheus.MustNewConstMetric(c.peers, prometheus.GaugeValue, peers)
	ch <- prometheus.MustNewConstMetric(c.capacity, prometheus.GaugeValue, capacity)
}
