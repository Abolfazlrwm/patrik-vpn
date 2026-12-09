// Command patrikctl performs operator tasks:
//
//	patrikctl migrate                         apply database migrations
//	patrikctl create-admin -email E [-role R]  create or promote a staff account (password from stdin)
//	patrikctl gen-keys                        print fresh PATRIK_JWT_KEYS / PATRIK_DATA_KEYS values
//
// It reads PATRIK_DATABASE_URL from the environment.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/patrikvpn/patrik-vpn/backend/internal/auth"
	"github.com/patrikvpn/patrik-vpn/backend/internal/store"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var err error
	switch os.Args[1] {
	case "migrate":
		err = migrate(ctx)
	case "create-admin":
		err = createAdmin(ctx, os.Args[2:])
	case "gen-keys":
		genKeys()
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: patrikctl migrate | create-admin -email E [-role super_admin] | gen-keys")
	os.Exit(2)
}

func open(ctx context.Context) (*pgx.Conn, error) {
	url := os.Getenv("PATRIK_DATABASE_URL")
	if url == "" {
		return nil, fmt.Errorf("PATRIK_DATABASE_URL is required")
	}
	return pgx.Connect(ctx, url)
}

func migrate(ctx context.Context) error {
	pool, err := store.Open(ctx, os.Getenv("PATRIK_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()
	applied, err := store.Migrate(ctx, pool)
	if err != nil {
		return err
	}
	fmt.Printf("applied %d migration(s): %v\n", len(applied), applied)
	return nil
}

func createAdmin(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("create-admin", flag.ExitOnError)
	email := fs.String("email", "", "e-mail address")
	role := fs.String("role", "super_admin", "role to grant")
	_ = fs.Parse(args)
	addr := auth.NormalizeEmail(*email)
	if addr == "" || !strings.Contains(addr, "@") {
		return fmt.Errorf("-email is required")
	}
	if !slices.Contains([]string{"super_admin", "admin", "support_agent", "infra_operator", "analyst"}, *role) {
		return fmt.Errorf("unknown role %q", *role)
	}
	fmt.Fprint(os.Stderr, "password (read from stdin): ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return fmt.Errorf("read password: %w", err)
	}
	password := strings.TrimRight(line, "\r\n")
	conn, err := open(ctx)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	var id uuid.UUID
	err = conn.QueryRow(ctx, `SELECT id FROM users WHERE email = $1`, addr).Scan(&id)
	if err == pgx.ErrNoRows {
		if err := auth.ValidatePassword(password, addr); err != nil {
			return err
		}
		hash, err := auth.HashPassword(password, auth.DefaultPasswordParams)
		if err != nil {
			return err
		}
		id, _ = uuid.NewV7()
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		stmts := []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO users (id, email, password_hash, email_verified_at) VALUES ($1, $2, $3, now())`, []any{id, addr, hash}},
			{`INSERT INTO user_profiles (user_id) VALUES ($1)`, []any{id}},
			{`INSERT INTO subscriptions (id, user_id, plan_id, status, current_period_start) VALUES ($2, $1, 'free', 'active', now())`, []any{id, uuid.New()}},
		}
		for _, s := range stmts {
			if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
				return err
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		fmt.Println("created account", addr)
	} else if err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, `INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, *role); err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, `INSERT INTO audit_logs (actor_email, action, target_type, target_id, metadata)
		VALUES ('patrikctl', 'user.roles.grant', 'user', $1, jsonb_build_object('role', $2::text))`, id.String(), *role); err != nil {
		return err
	}
	fmt.Printf("granted %s to %s; enable two-factor authentication before using the admin console in production\n", *role, addr)
	return nil
}

func genKeys() {
	key := func() string {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		return base64.StdEncoding.EncodeToString(b)
	}
	fmt.Printf("PATRIK_JWT_KEYS=k%s:%s\n", time.Now().Format("200601"), key())
	fmt.Printf("PATRIK_DATA_KEYS=d%s:%s\n", time.Now().Format("200601"), key())
}
