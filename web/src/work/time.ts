export function localInput(instant: string, zone: string) {
  const parts = new Intl.DateTimeFormat("sv-SE", {
    timeZone: zone,
    dateStyle: "short",
    timeStyle: "medium",
  });
  return parts.format(new Date(instant)).replace(" ", "T");
}

// Probe both sides of a possible offset change, then round-trip each
// candidate. Zero matches indicates a skipped time, two indicate a fold.
export function dueInstant(value: string, zone: string) {
  if (!value) return undefined;
  const local = value.length === 16 ? value + ":00" : value;
  const naive = Date.parse(local + "Z");
  const matches = new Set<string>();
  for (const probe of [naive - 86400000, naive + 86400000]) {
    const offset = Date.parse(localInput(new Date(probe).toISOString(), zone) + "Z") - probe;
    const candidate = new Date(naive - offset).toISOString();
    if (localInput(candidate, zone) === local) matches.add(candidate);
  }
  if (matches.size !== 1)
    throw Error(
      "This office time is skipped or repeated by a clock change. Choose a different time.",
    );
  return Array.from(matches)[0];
}
