import { siteDate, siteToISO } from './siteTime'

export type Freq = '' | 'DAILY' | 'WEEKLY' | 'MONTHLY' | 'YEARLY'

/** A rule as the repeat picker edits it. */
export interface RuleForm {
  freq: Freq
  interval: number
  /** "2nd Tuesday" / "last Friday" of the month; null repeats on the same date */
  monthly: { byDay: string; bySetPos: number } | null
  /** YYYY-MM-DD, the last day included; '' for none */
  until: string
  /** 0 for none */
  count: number
}

export const NO_REPEAT: RuleForm = { freq: '', interval: 1, monthly: null, until: '', count: 0 }

const DAY_CODES = ['SU', 'MO', 'TU', 'WE', 'TH', 'FR', 'SA']
const DAY_NAMES: Record<string, string> = {
  SU: 'Sunday', MO: 'Monday', TU: 'Tuesday', WE: 'Wednesday', TH: 'Thursday', FR: 'Friday', SA: 'Saturday',
}
const ORDINALS: Record<string, string> = {
  '1': '1st', '2': '2nd', '3': '3rd', '4': '4th', '5': '5th', '-1': 'last',
}

function ruleParts(rule: string): Record<string, string> {
  const parts: Record<string, string> = {}
  rule.split(';').forEach(p => {
    const [k, v] = p.split('=')
    if (k && v) parts[k.toUpperCase()] = v.toUpperCase()
  })
  return parts
}

export function monthlyLabel({ byDay, bySetPos }: { byDay: string; bySetPos: number | string }): string {
  return `${ORDINALS[bySetPos] || bySetPos + 'th'} ${DAY_NAMES[byDay] || byDay}`
}

/** The weekday-of-month a date (YYYY-MM-DD) falls on. */
export function weekdayOfMonth(date: string): { byDay: string; bySetPos: number } {
  const d = new Date(`${date}T00:00:00Z`)
  return { byDay: DAY_CODES[d.getUTCDay()], bySetPos: Math.ceil(d.getUTCDate() / 7) }
}

/**
 * The picker's view of a rule, or null when it has anything the picker can't
 * express: rebuilding such a rule would change the series.
 */
export function parseRule(rule: string, zone?: string): RuleForm | null {
  if (!rule) return NO_REPEAT
  const parts = ruleParts(rule)
  const { FREQ, INTERVAL, BYDAY, BYSETPOS, UNTIL, COUNT, ...others } = parts
  if (Object.keys(others).length > 0 || Object.keys(parts).length !== rule.split(';').filter(Boolean).length) return null
  if (FREQ !== 'DAILY' && FREQ !== 'WEEKLY' && FREQ !== 'MONTHLY' && FREQ !== 'YEARLY') return null

  const form: RuleForm = { ...NO_REPEAT, freq: FREQ, interval: Number(INTERVAL ?? 1) }
  if (form.interval !== 1 && !(FREQ === 'WEEKLY' && form.interval === 2)) return null

  if (BYDAY !== undefined || BYSETPOS !== undefined) {
    if (FREQ !== 'MONTHLY' || !DAY_CODES.includes(BYDAY) || !(BYSETPOS in ORDINALS)) return null
    form.monthly = { byDay: BYDAY, bySetPos: Number(BYSETPOS) }
  }

  if (UNTIL !== undefined) {
    const m = /^(\d{4})(\d\d)(\d\d)(?:T(\d{6})(Z)?)?$/.exec(UNTIL)
    if (!m || COUNT !== undefined) return null
    const [, year, month, day, time, utc] = m
    const date = `${year}-${month}-${day}`
    // Midnight UTC is what older rules stored for "until this day".
    form.until = utc && time !== '000000'
      ? siteDate(`${date}T${time.slice(0, 2)}:${time.slice(2, 4)}:${time.slice(4)}Z`, zone)
      : date
  }

  if (COUNT !== undefined) {
    form.count = Number(COUNT)
    if (!Number.isInteger(form.count) || form.count < 1) return null
  }
  return form
}

export function buildRule({ freq, interval, monthly, until, count }: RuleForm, zone?: string): string {
  if (!freq) return ''
  const parts = [`FREQ=${freq}`]
  if (interval > 1) parts.push(`INTERVAL=${interval}`)
  if (freq === 'MONTHLY' && monthly) parts.push(`BYDAY=${monthly.byDay}`, `BYSETPOS=${monthly.bySetPos}`)
  // the whole of the last day, in the site zone
  if (until) parts.push(`UNTIL=${siteToISO(until, '23:59:59', zone).replace(/[-:]/g, '').split('.')[0]}Z`)
  else if (count > 0) parts.push(`COUNT=${count}`)
  return parts.join(';')
}

/**
 * A "2nd Tuesday" rule that described the old start date follows it to the new
 * one. Every other rule is returned as it is.
 */
export function followStartDate(rule: string, from: string, to: string, zone?: string): string {
  const form = parseRule(rule, zone)
  if (!form?.monthly) return rule
  const before = weekdayOfMonth(from)
  if (form.monthly.byDay !== before.byDay) return rule
  const after = weekdayOfMonth(to)
  if (form.monthly.bySetPos === before.bySetPos) return buildRule({ ...form, monthly: after }, zone)
  // "last": the old date was in the final week of its month
  const next = new Date(`${from}T00:00:00Z`)
  next.setUTCDate(next.getUTCDate() + 7)
  if (form.monthly.bySetPos !== -1 || next.getUTCMonth() === Number(from.slice(5, 7)) - 1) return rule
  return buildRule({ ...form, monthly: { byDay: after.byDay, bySetPos: -1 } }, zone)
}

export function recurrenceLabel(rule: string): string {
  const parts = ruleParts(rule)
  const n = Number(parts.INTERVAL) || 1
  const every = (unit: string, once: string) => `Repeats ${n > 1 ? `every ${n} ${unit}s` : once}`

  switch (parts.FREQ) {
    case 'DAILY': return every('day', 'daily')
    case 'WEEKLY': return n === 2 ? 'Repeats fortnightly' : every('week', 'weekly')
    case 'MONTHLY': {
      const label = every('month', 'monthly')
      return parts.BYDAY && parts.BYSETPOS
        ? `${label} on the ${monthlyLabel({ byDay: parts.BYDAY, bySetPos: parts.BYSETPOS })}`
        : label
    }
    case 'YEARLY': return every('year', 'yearly')
    default: return 'Repeats'
  }
}
