import type { ReactNode } from "react";
import { ToastProvider } from "@patrik/ui";
import { AuthProvider } from "@/lib/auth";
import { AdminShell } from "@/components/AdminShell";
import "./globals.css";

export const metadata = { title: { default: "PATRIK VPN Admin", template: "%s · PATRIK VPN Admin" }, robots: { index: false } };
// Per-request rendering so the CSP nonce can be applied to inline scripts.
export const dynamic = "force-dynamic";

export default function RootLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="en" dir="ltr" data-theme="dark">
      <body className="min-h-screen bg-bg text-text">
        <AuthProvider>
          <ToastProvider>
            <AdminShell>{children}</AdminShell>
          </ToastProvider>
        </AuthProvider>
      </body>
    </html>
  );
}
