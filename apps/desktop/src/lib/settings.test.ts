import { describe, expect, it } from "vitest";
import type { PrivacyMode } from "@patrik/api-client";
import { applyMode, connectSettings, defaults, parseCidrs } from "./settings";

describe("desktop settings", () => {
  it("validates split-tunnel networks", () => {
    const { cidrs, invalid } = parseCidrs("10.0.0.0/8\n 192.168.1.0/24 \n\nfd00::/8\n999.1.1.1/8\n10.0.0.0/33\nexample.com");
    expect(cidrs).toEqual(["10.0.0.0/8", "192.168.1.0/24", "fd00::/8"]);
    expect(invalid).toEqual(["999.1.1.1/8", "10.0.0.0/33", "example.com"]);
  });

  it("never sends an empty include list (which would route nothing)", () => {
    const s = connectSettings({ ...defaults, splitMode: "include", splitCidrs: "" });
    expect(s.split_tunnel).toEqual({ mode: "off", cidrs: [] });
  });

  it("maps privacy modes to concrete engine settings", () => {
    const maximum: PrivacyMode = {
      id: "maximum",
      name: "Maximum Tunnel Protection",
      description: "",
      settings: {
        kill_switch: true, allow_lan: false, dns_mode: "tunnel_strict", block_ipv6_leaks: true, auto_reconnect: true,
        prefer_obfuscation: true, multihop: true, key_rotation_hours: 24, connection_history: false,
        connect_on_untrusted_networks: true, randomize_local_ports: true,
      },
    };
    const s = connectSettings({ ...defaults, ...applyMode(maximum) });
    expect(s).toMatchObject({ kill_switch: true, allow_lan: false, dns_mode: "tunnel_strict", block_ipv6_leaks: true });
    expect(applyMode(maximum).protocol).toBe("wireguard-vless-reality");
  });
});
