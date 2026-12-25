/**
 * Tells whether an observed element intersects now. Chrome can deliver "hidden"
 * and "visible" in one call, oldest first, so only the last entry is the
 * current state. Use it with an observer of a single element.
 */
export const isIntersectingNow = (entries: IntersectionObserverEntry[]): boolean =>
  entries.at(-1)?.isIntersecting ?? false
