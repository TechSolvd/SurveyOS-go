export function localInput(instant: string, zone: string) {
  const parts = new Intl.DateTimeFormat("sv-SE", {
    timeZone: zone,
    dateStyle: "short",
    timeStyle: "medium",
  });
  return parts
    .format(new Date(instant))
    .replace(" ", "T")
    .replace(/^[0-9]+/, (year) => year.padStart(4, "0"));
}

// Probe both sides of a possible offset change, then round-trip each
// candidate. Zero matches indicates a skipped time, two indicate a fold.
export function possibleInstants(value: string, zone: string): string[] {
  if (!/^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}(:[0-9]{2})?$/.test(value)) return [];
  const local = value.length === 16 ? value + ":00" : value;
  const naive = Date.parse(local + "Z");
  if (!Number.isFinite(naive)) return [];
  const matches = new Set<string>();
  for (const probe of [naive - 86400000, naive + 86400000]) {
    const offset = Date.parse(localInput(new Date(probe).toISOString(), zone) + "Z") - probe;
    if (!Number.isFinite(offset)) continue;
    const candidate = new Date(naive - offset).toISOString();
    if (localInput(candidate, zone) === local) matches.add(candidate);
  }
  return Array.from(matches).sort();
}

export function dueInstant(value: string, zone: string, original?: string) {
  if (!value) return undefined;
  const local = value.length === 16 ? value + ":00" : value;
  if (original && localInput(original, zone) === local) return original;
  const matches = possibleInstants(local, zone);
  if (matches.length !== 1)
    throw Error(
      "This office time is skipped or repeated by a clock change. Choose a different time.",
    );
  return matches[0];
}

export function age(start: string, asOf: string, zone = "America/New_York") {
  const day = (value: string) => Date.parse(localInput(value, zone).slice(0, 10) + "T00:00:00Z");
  return Math.max(0, (day(asOf) - day(start)) / 86400000);
}
