import type { ReactNode } from "react";
import { DashboardShell } from "@/components/dashboard/Shell";

export const metadata = { robots: { index: false } };

export default function Layout({ children }: { children: ReactNode }) {
  return <DashboardShell>{children}</DashboardShell>;
}
