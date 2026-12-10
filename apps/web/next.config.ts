import type { NextConfig } from "next";

// The API is proxied same-origin under /v1 so the HttpOnly refresh cookie
// (path /v1/auth/) and CSRF header work without cross-site cookies.
// Without an API (e.g. a static-only Vercel deployment) account features are
// switched off instead of failing: see proxy.ts and the header.
const apiOrigin = process.env.API_ORIGIN ?? (process.env.NODE_ENV === "production" ? "" : "http://localhost:8080");

const config: NextConfig = {
  output: process.env.VERCEL ? undefined : "standalone",
  env: { NEXT_PUBLIC_ACCOUNTS: apiOrigin ? "1" : "0" },
  poweredByHeader: false,
  reactStrictMode: true,
  transpilePackages: ["@patrik/api-client", "@patrik/i18n", "@patrik/ui"],
  async rewrites() {
    return apiOrigin ? [{ source: "/v1/:path*", destination: `${apiOrigin}/v1/:path*` }] : [];
  },
  async headers() {
    return [
      {
        source: "/:path*",
        headers: [
          { key: "X-Content-Type-Options", value: "nosniff" },
          { key: "X-Frame-Options", value: "DENY" },
          { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
          { key: "Permissions-Policy", value: "camera=(), microphone=(), geolocation=(), interest-cohort=()" },
          { key: "Strict-Transport-Security", value: "max-age=63072000; includeSubDomains" },
        ],
      },
    ];
  },
};

export default config;
