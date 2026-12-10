import { afterEach, describe, expect, it, vi } from "vitest";
import { NextRequest } from "next/server";
import { proxy } from "./proxy";

function request(path: string, headers: Record<string, string> = {}) {
  return new NextRequest(new URL(path, "https://www.example.com"), { headers });
}

afterEach(() => {
  vi.unstubAllEnvs();
});

describe("website proxy", () => {
  it("redirects account pages to downloads when the deployment has no API", () => {
    vi.stubEnv("NEXT_PUBLIC_ACCOUNTS", "0");
    for (const page of ["login", "register", "dashboard/devices"]) {
      const res = proxy(request(`/fa/${page}`));
      expect(res.status).toBe(307);
      expect(new URL(res.headers.get("location")!).pathname).toBe("/fa/download");
    }
    expect(proxy(request("/fa/pricing")).status).toBe(200);
    vi.stubEnv("NEXT_PUBLIC_ACCOUNTS", "1");
    expect(proxy(request("/fa/login")).status).toBe(200);
  });

  it("redirects to the negotiated locale", () => {
    const res = proxy(request("/pricing", { "accept-language": "fa-IR,fa;q=0.9,en;q=0.5" }));
    expect(res.status).toBe(307);
    expect(new URL(res.headers.get("location")!).pathname).toBe("/fa/pricing");
  });

  it("prefers the saved language cookie over Accept-Language", () => {
    const res = proxy(request("/", { "accept-language": "fa", cookie: "pv_locale=en" }));
    expect(new URL(res.headers.get("location")!).pathname).toBe("/en");
  });

  it("sets a fresh nonce-based CSP per request without unsafe-eval in production", () => {
    vi.stubEnv("NODE_ENV", "production");
    const a = proxy(request("/en")).headers.get("content-security-policy")!;
    const b = proxy(request("/en")).headers.get("content-security-policy")!;
    const nonce = (csp: string) => /'nonce-([^']+)'/.exec(csp)?.[1];
    expect(nonce(a)).toBeTruthy();
    expect(nonce(a)).not.toBe(nonce(b));
    expect(a).not.toContain("unsafe-eval");
    expect(a).toContain("frame-ancestors 'none'");
    expect(a).toContain("object-src 'none'");
    expect(a).not.toMatch(/script-src[^;]*'unsafe-inline'/);
  });
});
