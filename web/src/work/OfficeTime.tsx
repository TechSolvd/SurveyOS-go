import { useState } from "react";
import { field } from "./shared";
import { dueInstant, localInput, possibleInstants } from "./time";

const labels = {
  happenedAt: "Attempt time",
  decidedAt: "Decision time",
  startsAt: "Visit start",
  endsAt: "Visit end",
  startedAt: "Work start",
  endedAt: "Work finish",
};
const occurrencesFor = {
  next: "next contact",
  happenedAt: "attempt",
  decidedAt: "decision",
  startsAt: "visit start",
  endsAt: "visit end",
  startedAt: "work start",
  endedAt: "work finish",
};
type OfficeField = "next" | keyof typeof labels;

export function OfficeTime({
  zone,
  initial,
  name,
}: {
  zone: string;
  initial?: string;
  name: OfficeField;
}) {
  const [value, setValue] = useState(() => (initial ? localInput(initial, zone) : ""));
  const occurrences = possibleInstants(value, zone);
  const preferred =
    initial &&
    occurrences.find((iso) => Date.parse(iso) === Math.floor(Date.parse(initial) / 1000) * 1000);
  return (
    <>
      <label className="field">
        {name === "next"
          ? "Next contact (" + zone + ", optional)"
          : labels[name] + " (" + zone + ")"}
        <input
          type="datetime-local"
          step={name === "startedAt" || name === "endedAt" ? 60 : 1}
          name={name}
          required={name !== "next"}
          defaultValue={value}
          onChange={(e) => setValue(e.target.value)}
        />
      </label>
      {occurrences.length > 1 && (
        <label className="field">
          Which occurrence for {occurrencesFor[name]}?
          <select key={value} name={name + "Occurrence"} required defaultValue={preferred ?? ""}>
            <option value="" disabled>
              Choose the time offset
            </option>
            {occurrences.map((iso, i) => (
              <option key={iso} value={iso}>
                {i === 0 ? "First" : "Second"} ·{" "}
                {new Date(iso).toLocaleTimeString("en-US", {
                  timeZone: zone,
                  timeZoneName: "shortOffset",
                })}
              </option>
            ))}
          </select>
        </label>
      )}
    </>
  );
}

export function officeInstant(form: FormData, name: OfficeField, zone: string, initial?: string) {
  const selected = field(form, name + "Occurrence");
  const original =
    initial &&
    (!selected ||
      Math.floor(Date.parse(initial) / 1000) === Math.floor(Date.parse(selected) / 1000))
      ? initial
      : selected;
  return dueInstant(field(form, name), zone, original);
}
