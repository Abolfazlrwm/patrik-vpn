"use client";

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createClient, type AuthResult, type PatrikClient, type UserSummary } from "@patrik/api-client";

interface AuthState {
  client: PatrikClient;
  user: UserSummary | null;
  ready: boolean;
  setUser: (u: UserSummary | null) => void;
}

const Ctx = createContext<AuthState | null>(null);

/**
 * Keeps the access token in memory only. The refresh token lives in an
 * HttpOnly, SameSite=Strict cookie scoped to /v1/auth/ that scripts cannot read.
 */
export function AuthProvider({ children }: { children: ReactNode }) {
  const token = useRef<string | null>(null);
  const [user, setUser] = useState<UserSummary | null>(null);
  const [ready, setReady] = useState(false);

  const client = useMemo(
    () =>
      createClient({
        baseUrl: "",
        client: "web",
        tokens: {
          getAccessToken: () => token.current,
          setTokens: (r: AuthResult | null) => {
            token.current = r?.access_token ?? null;
            setUser(r?.user ?? null);
          },
        },
        onSessionExpired: () => setUser(null),
      }),
    [],
  );

  useEffect(() => {
    let alive = true;
    if (process.env.NEXT_PUBLIC_ACCOUNTS === "0") {
      // No API behind this deployment: nobody can be signed in.
      setReady(true);
      return;
    }
    client.refresh().finally(() => alive && setReady(true));
    return () => {
      alive = false;
    };
  }, [client]);

  return <Ctx.Provider value={{ client, user, ready, setUser }}>{children}</Ctx.Provider>;
}

export function useAuth(): AuthState {
  const v = useContext(Ctx);
  if (!v) throw new Error("useAuth outside AuthProvider");
  return v;
}

/** Loads data with loading/error states and a reload function. */
export function useLoad<T>(load: () => Promise<T>, deps: unknown[] = []) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [loading, setLoading] = useState(true);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const run = useCallback(load, deps);
  const reload = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setData(await run());
    } catch (e) {
      setError(e);
    } finally {
      setLoading(false);
    }
  }, [run]);
  useEffect(() => {
    void reload();
  }, [reload]);
  return { data, error, loading, reload, setData };
}
