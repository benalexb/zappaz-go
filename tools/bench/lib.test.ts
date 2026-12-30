import { expect, test } from 'bun:test'
import { alternate, median, numbers, parseProcesses, slope, spread, table, whole } from './lib.ts'

test('adds up the processes of a container', () => {
  const stat = (name: string, user: number, system: number) =>
    `stat 7 (${name}) S 0 7 7 0 -1 4194560 1 0 0 0 ${user} ${system} 0 0 20 0 5 0 100 1 1`
  const text = [
    stat('bun run) x', 150, 50),
    'Rss:                 100 kB',
    'Pss:                  60 kB',
    'VmHWM:\t     120 kB',
    stat('bun', 25, 0),
    'Rss:                  10 kB',
    'Pss:                   5 kB',
    'VmHWM:\t      11 kB',
  ].join('\n')
  expect(parseProcesses(text)).toEqual({ rssKib: 110, pssKib: 65, peakKib: 131, cpuSeconds: 2.25 })
  expect(() => parseProcesses('')).toThrow('no process')
})

test('median and spread', () => {
  expect(median([3, 1, 2])).toBe(2)
  expect(median([4, 1, 2, 3])).toBe(2.5)
  expect(() => median([])).toThrow()
  expect(spread([3, 1, 2], 1)).toBe('2.0 (1.0 to 3.0)')
  expect(spread([3], 0)).toBe('3')
})

test('slope needs two different points', () => {
  expect(slope([{ x: 1, y: 12 }, { x: 11, y: 32 }, { x: 21, y: 52 }])).toBeCloseTo(2)
  expect(slope([{ x: 1, y: 12 }, { x: 1, y: 13 }])).toBeNull()
})

test('alternates the first app', () => {
  expect([0, 1, 2].map((round) => alternate(['go', 'lite'], round)[0])).toEqual(['go', 'lite', 'go'])
})

test('refuses numbers that make no sense', () => {
  expect(numbers('0,0.5', 'rate', 0)).toEqual([0, 0.5])
  for (const bad of ['', '1,', 'x', '-1']) expect(() => whole(bad, 'sessions', 1)).toThrow('--sessions')
  expect(() => whole('1.5', 'sessions', 1)).toThrow('whole')
})

test('writes a Markdown table', () => {
  expect(table(['a', 'b'], [['1', '2']])).toBe('| a | b |\n| --- | --- |\n| 1 | 2 |')
})
