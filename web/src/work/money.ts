export function cents(value: string) {
  if (!/^[0-9]{1,12}(\.[0-9]{1,2})?$/.test(value))
    throw Error("Use nonnegative amounts with at most 12 whole digits and two decimal places.");
  const [whole, fraction = ""] = value.split(".");
  return Number(whole + fraction.padEnd(2, "0"));
}
