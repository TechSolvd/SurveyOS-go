import { expect, it } from "vite-plus/test";
import { dueInstant } from "./time";
it("uses office time and rejects skipped and repeated hours", () => {
  const zone = "America/New_York";
  expect(dueInstant("2026-01-05T10:00", zone)).toBe("2026-01-05T15:00:00.000Z");
  expect(dueInstant("2026-06-05T10:00", zone)).toBe("2026-06-05T14:00:00.000Z");
  expect(() => dueInstant("2026-03-08T02:30", zone)).toThrow();
  expect(() => dueInstant("2026-11-01T01:30", zone)).toThrow();
});
