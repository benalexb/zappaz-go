import { expect, test } from 'bun:test'
import { alternate, median, numbers, overloaded, parseCpuSeconds, parseMemory, slope, spread, table, whole } from './lib.ts'

test('adds up the memory of the processes', () => {
  const text = [
    'Rss:                 100 kB',
    'Pss:                  60 kB',
    'VmHWM:\t     120 kB',
    'Rss:                  10 kB',
    'Pss:                   5 kB',
    'VmHWM:\t      11 kB',
  ].join('\n')
  expect(parseMemory(text)).toEqual({ rssKib: 110, pssKib: 65, peakKib: 131 })
  expect(() => parseMemory('')).toThrow('no memory')
})

test('reads the CPU time of both cgroup versions', () => {
  expect(parseCpuSeconds('usage_usec 2500000\nuser_usec 2000000\nsystem_usec 500000')).toBe(2.5)
  expect(parseCpuSeconds('usage_nsec 2500000000')).toBe(2.5)
  expect(() => parseCpuSeconds('')).toThrow('no CPU time')
})

test('notices an app that did not keep up', () => {
  // 1000 messages at 2000/s are due within half a second.
  expect(overloaded({ rate: 2000, sessions: 1, messages: 1000, seconds: 1.2 })).toBe(true)
  expect(overloaded({ rate: 100, sessions: 1, messages: 3000, seconds: 32.5 })).toBe(true)
  expect(overloaded({ rate: 100, sessions: 1, messages: 3000, seconds: 30.01 })).toBe(false)
  // The sessions are spread over the first interval, so the last of 10 starts 0.9 intervals after the first.
  expect(overloaded({ rate: 0.2, sessions: 10, messages: 20, seconds: 9.55 })).toBe(false)
  expect(overloaded({ rate: 0, sessions: 1, messages: 10, seconds: 100 })).toBe(false)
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
  for (const bad of ['', 'x', '-1']) expect(() => whole(bad, 'sessions', 1)).toThrow('--sessions')
  // An empty part would be 0, which is the highest speed.
  for (const bad of ['', '1,', ',1', '1, ,2']) expect(() => numbers(bad, 'rate', 0)).toThrow('--rate')
  expect(() => whole('1.5', 'sessions', 1)).toThrow('whole')
})

test('writes a Markdown table', () => {
  expect(table(['a', 'b'], [['1', '2']])).toBe('| a | b |\n| --- | --- |\n| 1 | 2 |')
})
