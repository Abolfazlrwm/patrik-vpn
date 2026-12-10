import { describe, expect, it, vi } from "vitest";
import { ApiError, createClient } from "./client";
import type { AuthResult } from "./types";

const user = { id: "u1", email: "a@example.com", email_verified: true, mfa_enabled: false, roles: [], locale: "en" as const };

function auth(access: string, refresh?: string): AuthResult {
  return { access_token: access, token_type: "Bearer", expires_in: 900, refresh_token: refresh, session_id: "s1", user };
}

function json(status: number, body: unknown, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });
}

/** In-memory token store mirroring what native clients do. */
function memoryTokens(refresh: string | null) {
  let access: string | null = null;
  let rt = refresh;
  return {
    getAccessToken: () => access,
    getRefreshToken: () => rt,
    setTokens: (r: AuthResult | null) => {
      access = r?.access_token ?? null;
      rt = r ? (r.refresh_token ?? rt) : null;
    },
    current: () => ({ access, rt }),
  };
}

describe("api-client", () => {
  it("maps error envelopes to ApiError with stable codes and Retry-After", async () => {
    const fetch = vi.fn(async () => json(429, { error: { code: "rate_limited", message: "slow down" } }, { "Retry-After": "7" }));
    const client = createClient({ baseUrl: "https://api.test", client: "desktop", tokens: memoryTokens(null), fetch });
    const err = await client.vpn.protocols().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).code).toBe("rate_limited");
    expect((err as ApiError).status).toBe(429);
    expect((err as ApiError).retryAfter).toBe(7);
  });

  it("reports unreachable services as network_error", async () => {
    const fetch = vi.fn(async () => {
      throw new TypeError("fetch failed");
    });
    const client = createClient({ baseUrl: "https://api.test", client: "desktop", tokens: memoryTokens(null), fetch });
    await expect(client.vpn.status()).rejects.toMatchObject({ code: "network_error", status: 0 });
  });

  it("refreshes once for concurrent 401s and retries with the new token", async () => {
    const tokens = memoryTokens("r1");
    let refreshes = 0;
    const fetch = vi.fn(async (url: string | URL | Request, init?: RequestInit) => {
      const path = String(url).replace("https://api.test", "");
      if (path === "/v1/auth/refresh") {
        refreshes++;
        expect(JSON.parse(String(init?.body))).toEqual({ refresh_token: "r1" });
        await new Promise((r) => setTimeout(r, 10));
        return json(200, auth("a2", "r2"));
      }
      const authz = new Headers(init?.headers).get("Authorization");
      return authz === "Bearer a2" ? json(200, { devices: [] }) : json(401, { error: { code: "invalid_token", message: "expired" } });
    });
    const client = createClient({ baseUrl: "https://api.test", client: "android", tokens, fetch });
    const results = await Promise.all([client.devices.list(), client.devices.list(), client.devices.list()]);
    expect(results.every((r) => Array.isArray(r.devices))).toBe(true);
    expect(refreshes).toBe(1);
    expect(tokens.current()).toEqual({ access: "a2", rt: "r2" });
  });

  it("signals session expiry when the refresh token is rejected", async () => {
    const tokens = memoryTokens("revoked");
    const onSessionExpired = vi.fn();
    const fetch = vi.fn(async (url: string | URL | Request) =>
      String(url).endsWith("/v1/auth/refresh")
        ? json(401, { error: { code: "invalid_token", message: "reused" } })
        : json(401, { error: { code: "unauthorized", message: "authentication required" } }),
    );
    const client = createClient({ baseUrl: "https://api.test", client: "desktop", tokens, fetch, onSessionExpired });
    await expect(client.me.get()).rejects.toMatchObject({ status: 401 });
    expect(onSessionExpired).toHaveBeenCalledTimes(1);
    expect(tokens.current().rt).toBeNull();
  });

  it("browsers refresh with the cookie and the CSRF header, never a body token", async () => {
    const seen: { credentials?: RequestCredentials; csrf: string | null; body: unknown }[] = [];
    const fetch = vi.fn(async (url: string | URL | Request, init?: RequestInit) => {
      if (String(url).endsWith("/v1/auth/refresh")) {
        seen.push({ credentials: init?.credentials, csrf: new Headers(init?.headers).get("X-Patrik-CSRF"), body: init?.body });
        return json(200, auth("a2"));
      }
      return json(200, {});
    });
    const client = createClient({ baseUrl: "", client: "web", tokens: memoryTokens(null), fetch });
    expect(await client.refresh()).toBe(true);
    expect(seen).toEqual([{ credentials: "include", csrf: "1", body: undefined }]);
  });

  it("sends the client kind on login and stores the returned tokens", async () => {
    const tokens = memoryTokens(null);
    const fetch = vi.fn(async (_url: string | URL | Request, init?: RequestInit) => {
      expect(JSON.parse(String(init?.body))).toMatchObject({ email: "a@example.com", client: "desktop", device_id: "d1" });
      return json(200, auth("a1", "r1"));
    });
    const client = createClient({ baseUrl: "https://api.test", client: "desktop", tokens, fetch });
    await client.auth.login({ email: "a@example.com", password: "pw", device_id: "d1" });
    expect(tokens.current()).toEqual({ access: "a1", rt: "r1" });
  });
});
