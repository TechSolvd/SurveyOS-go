import { expect, it } from "vite-plus/test";
import { dayBoundary, visitInterval } from "./visitTime";
import { possibleInstants } from "./time";

const zone = "America/New_York";

it("uses consecutive local midnights for both short and long all-day visits", () => {
  for (const [day, hours] of [
    ["2026-03-08", 23],
    ["2026-11-01", 25],
  ] as const) {
    const { startsAt, endsAt } = visitInterval(
      dayBoundary(day, zone),
      dayBoundary(day, zone, true),
      zone,
    );
    expect(Date.parse(endsAt) - Date.parse(startsAt)).toBe(hours * 3600000);
    expect(startsAt).toContain("T00:00:00");
    expect(endsAt).toContain("T00:00:00");
  }
});

it("distinguishes both occurrences and rejects empty or reversed bookings", () => {
  const [first, second] = possibleInstants("2026-11-01T01:30", zone);
  expect(visitInterval(first, second, zone)).toEqual({
    startsAt: "2026-11-01T01:30:00.000-04:00",
    endsAt: "2026-11-01T01:30:00.000-05:00",
  });
  expect(() => visitInterval(second, first, zone)).toThrow();
  expect(() => visitInterval(first, first, zone)).toThrow();
  expect(() => visitInterval(undefined, second, zone)).toThrow();
  expect(() => dayBoundary("2026-02-29", zone)).toThrow();
});

it("rejects skipped or repeated local midnights and preserves sub-minute visits", () => {
  expect(() => dayBoundary("2018-11-04", "America/Sao_Paulo")).toThrow();
  expect(() => dayBoundary("2024-11-03", "America/Havana")).toThrow();
  expect(visitInterval("2026-07-01T12:34:45.123Z", "2026-07-01T13:35:55.456Z", zone)).toEqual({
    startsAt: "2026-07-01T08:34:45.123-04:00",
    endsAt: "2026-07-01T09:35:55.456-04:00",
  });
});
