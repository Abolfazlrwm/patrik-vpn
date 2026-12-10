import { afterEach, describe, expect, it, vi } from "vitest";
import { NextRequest } from "next/server";
import { proxy } from "./proxy";

afterEach(() => {
  vi.unstubAllEnvs();
});

describe("admin proxy", () => {
  it("adds a per-request nonce CSP and keeps the console out of search engines", () => {
    vi.stubEnv("NODE_ENV", "production");
    const res = proxy(new NextRequest("https://admin.example.com/users"));
    const csp = res.headers.get("content-security-policy")!;
    expect(csp).toMatch(/script-src 'self' 'nonce-[^']+' 'strict-dynamic'/);
    expect(csp).not.toContain("unsafe-eval");
    expect(res.headers.get("x-robots-tag")).toBe("noindex, nofollow");
  });
});
