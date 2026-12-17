import { dueInstant, localInput } from "./time";

// Convert an exact instant to an office wall clock with its own offset.
// Start and end can have different offsets even on the same local day.
export function officeOffset(instant: string, zone: string) {
  const local = localInput(instant, zone);
  const minutes = Math.round((Date.parse(local + "Z") - Date.parse(instant)) / 60000);
  const hours = Math.floor(Math.abs(minutes) / 60);
  const remainder = Math.abs(minutes) % 60;
  const fraction = instant.match(/\.\d+/)?.[0] ?? "";
  return (
    local +
    fraction +
    (minutes < 0 ? "-" : "+") +
    String(hours).padStart(2, "0") +
    ":" +
    String(remainder).padStart(2, "0")
  );
}

export function dayBoundary(day: string, zone: string, next = false) {
  const date = new Date(day + "T00:00:00Z");
  if (!Number.isFinite(date.getTime()) || date.toISOString().slice(0, 10) !== day)
    throw Error("Enter a valid date.");
  if (next) date.setUTCDate(date.getUTCDate() + 1);
  return dueInstant(date.toISOString().slice(0, 10) + "T00:00", zone)!;
}

export function visitInterval(
  startsAt: string | undefined,
  endsAt: string | undefined,
  zone: string,
) {
  if (!startsAt || !endsAt || Date.parse(startsAt) >= Date.parse(endsAt))
    throw Error("The visit must end after it starts.");
  return { startsAt: officeOffset(startsAt, zone), endsAt: officeOffset(endsAt, zone) };
}
