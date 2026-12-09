import { describe, expect, it } from "vitest";
import { en } from "./en";
import { fa } from "./fa";
import { countryName, dir, fill, formatBytes, formatDuration, formatNumber, formatRate, negotiate } from "./index";

function keys(o: object, prefix = ""): string[] {
  return Object.entries(o).flatMap(([k, v]) => (typeof v === "object" ? keys(v as object, `${prefix}${k}.`) : [`${prefix}${k}`]));
}

describe("i18n", () => {
  it("Persian provides every English key with non-empty text", () => {
    expect(keys(fa)).toEqual(keys(en));
    for (const k of keys(fa)) {
      const v = k.split(".").reduce<unknown>((o, p) => (o as Record<string, unknown>)[p], fa);
      expect(String(v).length, k).toBeGreaterThan(0);
    }
  });

  it("uses RTL for Persian and Persian digits", () => {
    expect(dir("fa")).toBe("rtl");
    expect(dir("en")).toBe("ltr");
    expect(formatNumber(1234, "fa")).toBe("۱٬۲۳۴");
    expect(formatNumber(1234, "en")).toBe("1,234");
  });

  it("formats sizes, rates and durations", () => {
    expect(formatBytes(0, "en")).toBe("0 B");
    expect(formatBytes(1536, "en")).toBe("1.5 KB");
    expect(formatBytes(10 * 1024 ** 3, "en")).toBe("10 GB");
    expect(formatRate(125000, "en")).toBe("1 Mbit/s");
    expect(formatDuration(3723, "en")).toBe("1:02:03");
    expect(formatDuration(3723, "fa")).toBe("۱:۰۲:۰۳");
  });

  it("negotiates locales and fills templates", () => {
    expect(negotiate("fa-IR,fa;q=0.9,en;q=0.8")).toBe("fa");
    expect(negotiate("de-DE,en;q=0.5")).toBe("en");
    expect(negotiate(undefined)).toBe("en");
    expect(fill("ends on {date}", { date: "x" })).toBe("ends on x");
    expect(countryName("DE", "en")).toBe("Germany");
  });
});
