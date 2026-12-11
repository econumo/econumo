// The browser's own clock style: "5 PM" where 12-hour time is the norm, "17" elsewhere.
const hourFormat = new Intl.DateTimeFormat(undefined, { hour: 'numeric' })

export function formatHour(hour: number): string {
  return hourFormat.format(new Date(2000, 0, 1, hour))
}
