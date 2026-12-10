import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { DEMO } from "./demo";
import { ApiError, createClient, type AuthResult, type PatrikClient, type UserSummary } from "@patrik/api-client";
import { daemonApi, secrets } from "./native";

const API_BASE = (import.meta.env.VITE_API_BASE_URL as string | undefined) ?? "http://127.0.0.1:8080";
const REFRESH_KEY = "refresh_token";
const DEVICE_KEY = "pv_device_id";
const PLATFORM = navigator.userAgent.includes("Windows") ? "windows" : navigator.userAgent.includes("Mac") ? "macos" : "linux";

interface Session {
  client: PatrikClient;
  user: UserSummary | null;
  ready: boolean;
  deviceId: string | null;
  signIn: (email: string, password: string, code?: { totp?: string; recovery?: string }) => Promise<void>;
  signUp: (email: string, password: string, locale: "en" | "fa") => Promise<void>;
  signOut: () => Promise<void>;
  ensureDevice: () => Promise<string>;
}

const Ctx = createContext<Session | null>(null);

/**
 * The access token stays in memory; the refresh token is kept in the OS
 * keychain via the Rust side. The device's WireGuard key never leaves the
 * privileged daemon — only its public key is registered.
 */
export function SessionProvider({ children }: { children: ReactNode }) {
  const access = useRef<string | null>(null);
  const [user, setUser] = useState<UserSummary | null>(null);
  const [ready, setReady] = useState(false);
  const [deviceId, setDeviceId] = useState<string | null>(() => localStorage.getItem(DEVICE_KEY));

  const client = useMemo(
    () =>
      createClient({
        baseUrl: API_BASE,
        client: "desktop",
        tokens: {
          getAccessToken: () => access.current,
          getRefreshToken: () => secrets.get(REFRESH_KEY),
          setTokens: async (r: AuthResult | null) => {
            access.current = r?.access_token ?? null;
            setUser(r?.user ?? null);
            if (r?.refresh_token) await secrets.set(REFRESH_KEY, r.refresh_token);
            if (!r) await secrets.remove(REFRESH_KEY);
          },
        },
        onSessionExpired: () => setUser(null),
      }),
    [],
  );

  useEffect(() => {
    if (DEMO) {
      setReady(true); // the browser demo has no account backend
      return;
    }
    client.refresh().finally(() => setReady(true));
  }, [client]);

  const ensureDevice = useCallback(async (): Promise<string> => {
    const { public_key } = await daemonApi.publicKey();
    const { devices } = await client.devices.list();
    const existing = devices.find((d) => d.wg_public_key === public_key);
    if (existing) {
      localStorage.setItem(DEVICE_KEY, existing.id);
      setDeviceId(existing.id);
      return existing.id;
    }
    const name = `${PLATFORM === "windows" ? "Windows" : PLATFORM === "macos" ? "Mac" : "Linux"} computer`;
    const d = await client.devices.create({ name, platform: PLATFORM, wg_public_key: public_key, client_version: "0.1.0" });
    localStorage.setItem(DEVICE_KEY, d.id);
    setDeviceId(d.id);
    // Re-authenticate so the session is bound to this device (needed for configs).
    await client.refresh();
    return d.id;
  }, [client]);

  const signIn = useCallback(
    async (email: string, password: string, code?: { totp?: string; recovery?: string }) => {
      await client.auth.login({ email, password, totp_code: code?.totp, recovery_code: code?.recovery, device_id: deviceId ?? undefined });
    },
    [client, deviceId],
  );

  const signUp = useCallback(
    async (email: string, password: string, locale: "en" | "fa") => {
      await client.auth.register(email, password, locale);
    },
    [client],
  );

  const signOut = useCallback(async () => {
    await daemonApi.disconnect().catch(() => undefined);
    await client.auth.logout().catch((e: unknown) => {
      if (!(e instanceof ApiError)) throw e;
    });
  }, [client]);

  return <Ctx.Provider value={{ client, user, ready, deviceId, signIn, signUp, signOut, ensureDevice }}>{children}</Ctx.Provider>;
}

export function useSession(): Session {
  const v = useContext(Ctx);
  if (!v) throw new Error("useSession outside SessionProvider");
  return v;
}
