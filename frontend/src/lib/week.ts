export const WEEK_DAYS = ['sunday', 'monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday'] as const
export type WeekStart = (typeof WEEK_DAYS)[number]

const LABELS = ['Su', 'Mo', 'Tu', 'We', 'Th', 'Fr', 'Sa']

/** Index of the day in Date#getDay() terms (0 = Sunday). An unset or unknown value means Sunday. */
function startIndex(weekStartsOn: string | undefined): number {
  const i = WEEK_DAYS.indexOf(weekStartsOn as WeekStart)
  return i < 0 ? 0 : i
}

/** Column headings for the month grid, starting on the configured day. */
export function weekdayLabels(weekStartsOn: WeekStart): string[] {
  const i = startIndex(weekStartsOn)
  return [...LABELS.slice(i), ...LABELS.slice(0, i)]
}

/** Empty cells before the 1st of a month, given that day's Date#getDay() (0 = Sunday). */
export function leadingBlanks(firstDayOfMonthDow: number, weekStartsOn: WeekStart): number {
  return (firstDayOfMonthDow - startIndex(weekStartsOn) + 7) % 7
}
