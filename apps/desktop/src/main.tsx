import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { ToastProvider } from "@patrik/ui";
import { App } from "./App";
import { DemoShell } from "./DemoShell";
import { DEMO } from "./lib/demo";
import { SessionProvider } from "./lib/session";
import "./styles.css";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ToastProvider>
      <SessionProvider>
        {DEMO ? (
          <DemoShell>
            <App />
          </DemoShell>
        ) : (
          <App />
        )}
      </SessionProvider>
    </ToastProvider>
  </StrictMode>,
);
