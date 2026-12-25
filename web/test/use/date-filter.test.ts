import { afterEach, describe, expect, setSystemTime, test } from 'bun:test'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { getDateRangeFromFilter } from '../../src/lib/utils/date-filter'

const components = join(import.meta.dir, '../../src/components/use')

// Local time, like the filter: the user's calendar day decides the range.
function range(filter: string, now: Date) {
  setSystemTime(now)
  return getDateRangeFromFilter(filter)
}

const afternoon = new Date(2026, 6, 15, 14, 30, 45)
const expected = {
  today: ['2026-07-15T00:00:00', '2026-07-15T23:59:59', 'day'],
  yesterday: ['2026-07-14T00:00:00', '2026-07-14T23:59:59', 'day'],
  'last-7-days': ['2026-07-08T00:00:00', '2026-07-15T23:59:59', 'day'],
  'last-30-days': ['2026-06-15T00:00:00', '2026-07-15T23:59:59', 'day'],
  'current-month': ['2026-07-01T00:00:00', '2026-07-15T23:59:59', 'day'],
  'last-60-days': ['2026-05-16T00:00:00', '2026-07-15T23:59:59', 'day'],
  'last-90-days': ['2026-04-16T00:00:00', '2026-07-15T23:59:59', 'week'],
  'last-180-days': ['2026-01-16T00:00:00', '2026-07-15T23:59:59', 'month'],
  'current-year': ['2026-01-01T00:00:00', '2026-07-15T23:59:59', 'month'],
}

afterEach(() => {
  setSystemTime()
})

describe('getDateRangeFromFilter', () => {
  test.each(Object.entries(expected))('%s', (filter, [startDate, endDate, granularity]) => {
    expect(range(filter, afternoon)).toEqual({ startDate, endDate, granularity })
  })

  test.each([
    ['yesterday', '2025-12-31T00:00:00', '2025-12-31T23:59:59'],
    ['last-7-days', '2025-12-25T00:00:00', '2026-01-01T23:59:59'],
    ['last-30-days', '2025-12-02T00:00:00', '2026-01-01T23:59:59'],
    ['current-month', '2026-01-01T00:00:00', '2026-01-01T23:59:59'],
    ['current-year', '2026-01-01T00:00:00', '2026-01-01T23:59:59'],
  ])('%s on the first day of a year', (filter, startDate, endDate) => {
    expect(range(filter, new Date(2026, 0, 1))).toMatchObject({ startDate, endDate })
  })

  test.each([
    ['the first', new Date(2026, 6, 15, 0, 0, 0)],
    ['the last', new Date(2026, 6, 15, 23, 59, 59, 999)],
  ])('keeps the same calendar day at %s moment of it', (_, now) => {
    expect(range('today', now)).toEqual(range('today', afternoon))
    expect(range('last-7-days', now)).toEqual(range('last-7-days', afternoon))
  })

  test('an unknown filter has no range', () => {
    expect(range('unknown', afternoon)).toEqual({ granularity: 'day' })
  })
})

// The keys are plain strings, so a typo in a component would silently ask for
// every message instead of failing to compile.
describe('usage filter components', () => {
  test('the select offers exactly the filters that have a range', async () => {
    const source = await readFile(join(components, 'SelectDateFilter.tsx'), 'utf8')
    const values = [...source.matchAll(/<SelectItem value="([^"]+)">/g)].map((match) => match[1])
    expect(values).toEqual(Object.keys(expected))
  })

  test.each(['SelectDateFilter.tsx', 'UseContent.tsx', 'useChart.tsx'])(
    '%s defaults to the last 30 days',
    async (file) => {
      expect(await readFile(join(components, file), 'utf8')).toContain("'last-30-days'")
    },
  )
})
