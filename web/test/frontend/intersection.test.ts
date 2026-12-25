import { expect, test } from 'bun:test'
import { isOnScreen } from '../../src/lib/intersection'

const entries = (...states: boolean[]) =>
  states.map((isIntersecting) => ({ isIntersecting }) as IntersectionObserverEntry)

test.each([
  ['one visible entry', [true], true],
  ['one hidden entry', [false], false],
  ['hidden, then visible', [false, true], true],
  ['visible, then hidden', [true, false], false],
  ['no entry', [], false],
])('the last entry says whether an element is on screen: %s', (_, states, expected) => {
  expect(isOnScreen(entries(...states))).toBe(expected)
})
