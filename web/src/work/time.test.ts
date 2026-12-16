import { expect, it } from "vite-plus/test";
import { age, dueInstant, possibleInstants } from "./time";
it("uses office time and rejects skipped and repeated hours", () => {
  const zone = "America/New_York";
  expect(dueInstant("2026-01-05T10:00", zone)).toBe("2026-01-05T15:00:00.000Z");
  expect(dueInstant("2026-06-05T10:00", zone)).toBe("2026-06-05T14:00:00.000Z");
  expect(() => dueInstant("2026-03-08T02:30", zone)).toThrow();
  expect(() => dueInstant("2026-11-01T01:30", zone)).toThrow();
});

it("counts office midnights across short nights and clock changes", () => {
  const zone = "America/New_York";
  expect(age("2026-03-08T04:00:00Z", "2026-03-08T06:00:00Z", zone)).toBe(1);
  expect(age("2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z", zone)).toBe(1);
  expect(age("2026-11-01T04:00:00Z", "2026-11-02T04:30:00Z", zone)).toBe(0);
});

it("preserves an unchanged deadline through a repeated hour", () => {
  const original = "2026-11-01T01:30:00.123456-04:00";
  expect(dueInstant("2026-11-01T01:30", "America/New_York", original)).toBe(original);
});

it("handles intermediate years during keyboard entry", () => {
  for (const year of ["0002", "0020", "0202", "2026"]) {
    expect(possibleInstants(year + "-12-16T10:00", "America/New_York")).toHaveLength(1);
  }
  expect(possibleInstants("10000-12-16T10:00", "America/New_York")).toEqual([]);
});

it("round-trips nonzero seconds and preserves unchanged fractional seconds", () => {
  const zone = "America/New_York";
  const local = "2026-01-05T10:00:37";
  const original = "2026-01-05T15:00:37.123456Z";
  expect(possibleInstants(local, zone)).toEqual(["2026-01-05T15:00:37.000Z"]);
  expect(dueInstant(local, zone, original)).toBe(original);
  const second = "2026-11-01T06:30:37.000Z";
  expect(possibleInstants("2026-11-01T01:30:37", zone)[1]).toBe(second);
  expect(dueInstant("2026-11-01T01:30:37", zone, second)).toBe(second);
});
