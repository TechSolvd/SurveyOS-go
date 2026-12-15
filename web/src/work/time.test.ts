import { expect, it } from "vite-plus/test";
import { age, dueInstant } from "./time";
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
