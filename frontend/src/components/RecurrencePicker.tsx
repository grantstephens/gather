import { useState, useEffect, useRef } from 'preact/hooks'
import {
  NO_REPEAT, buildRule, followStartDate, monthlyLabel, parseRule, recurrenceLabel, weekdayOfMonth,
  type Freq, type RuleForm,
} from '../lib/recurrence'
import './RecurrencePicker.css'

interface Props {
  value: string
  onChange: (rule: string) => void
  /** YYYY-MM-DD */
  startDate?: string
}

// The rule is only rewritten when the user changes something, so opening an
// event never alters its series.
export function RecurrencePicker({ value, onChange, startDate }: Props) {
  // null: a rule the picker can't express, shown as it is until replaced
  const parsed = parseRule(value)
  const form = parsed ?? NO_REPEAT
  // "Until" is selected before there is a date to put in the rule
  const [untilChosen, setUntilChosen] = useState(false)
  const lastStart = useRef(startDate ?? '')

  useEffect(() => {
    if (!startDate) return
    const previous = lastStart.current
    lastStart.current = startDate
    if (!previous || previous === startDate) return
    const next = followStartDate(value, previous, startDate)
    if (next !== value) onChange(next)
  }, [startDate])

  const update = (change: Partial<RuleForm>) => onChange(buildRule({ ...form, ...change }))

  const handleFreqChange = (val: string) => {
    if (val === 'CUSTOM') return
    if (val === 'FORTNIGHTLY') update({ freq: 'WEEKLY', interval: 2, monthly: null })
    else update({ freq: val as Freq, interval: 1, monthly: null })
  }

  const handleEndChange = (mode: 'never' | 'until' | 'count') => {
    setUntilChosen(mode === 'until')
    update({ until: '', count: mode === 'count' ? 4 : 0 })
  }

  const currentFreqValue = !parsed
    ? 'CUSTOM'
    : form.freq === 'WEEKLY' && form.interval === 2 ? 'FORTNIGHTLY' : form.freq
  const endMode = form.until || untilChosen ? 'until' : form.count ? 'count' : 'never'
  const weekday = form.monthly ?? (startDate ? weekdayOfMonth(startDate) : null)

  return (
    <div class="recurrence-picker">
      <select
        value={currentFreqValue}
        onChange={(e) => handleFreqChange((e.target as HTMLSelectElement).value)}
        class="recurrence-freq"
      >
        {!parsed && <option value="CUSTOM">{recurrenceLabel(value)} (custom, kept as it is)</option>}
        <option value="">Does not repeat</option>
        <option value="DAILY">Daily</option>
        <option value="WEEKLY">Weekly</option>
        <option value="FORTNIGHTLY">Fortnightly</option>
        <option value="MONTHLY">Monthly</option>
        <option value="YEARLY">Yearly</option>
      </select>

      {form.freq === 'MONTHLY' && weekday && (
        <div class="recurrence-monthly-mode">
          <label>
            <input type="radio" name="monthlyMode" checked={!form.monthly} onChange={() => update({ monthly: null })} />
            Same date each month
          </label>
          <label>
            <input type="radio" name="monthlyMode" checked={!!form.monthly} onChange={() => update({ monthly: weekday })} />
            {monthlyLabel(weekday)} each month
          </label>
        </div>
      )}

      {form.freq && (
        <div class="recurrence-end">
          <span class="recurrence-end-label">Ends</span>
          <div class="recurrence-end-options">
            <label>
              <input type="radio" name="endMode" checked={endMode === 'never'} onChange={() => handleEndChange('never')} />
              Never
            </label>
            <label>
              <input type="radio" name="endMode" checked={endMode === 'until'} onChange={() => handleEndChange('until')} />
              Until
              {endMode === 'until' && (
                <input type="date" value={form.until} onInput={(e) => update({ until: (e.target as HTMLInputElement).value, count: 0 })} class="recurrence-until-date" />
              )}
            </label>
            <label>
              <input type="radio" name="endMode" checked={endMode === 'count'} onChange={() => handleEndChange('count')} />
              After
              {endMode === 'count' && (
                <>
                  <input type="number" min="1" max="365" value={form.count} onInput={(e) => update({ count: parseInt((e.target as HTMLInputElement).value) || 1 })} class="recurrence-count-input" />
                  occurrences
                </>
              )}
            </label>
          </div>
        </div>
      )}
    </div>
  )
}
