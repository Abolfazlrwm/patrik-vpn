import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { ToastProvider } from "@patrik/ui";
import { App } from "./App";
import { SessionProvider } from "./lib/session";
import "./styles.css";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ToastProvider>
      <SessionProvider>
        <App />
      </SessionProvider>
    </ToastProvider>
  </StrictMode>,
);
