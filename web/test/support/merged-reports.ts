/**
 * Reports "hidden" just before each "visible", in the same call. Chrome does
 * this when an element comes into view before its first report is delivered,
 * and a test cannot time that.
 */
export class MergedReportsObserver extends IntersectionObserver {
  constructor(callback: IntersectionObserverCallback, options?: IntersectionObserverInit) {
    super(
      (entries, observer) =>
        callback(
          entries.flatMap((entry) =>
            entry.isIntersecting
              ? [{ target: entry.target, isIntersecting: false } as IntersectionObserverEntry, entry]
              : [entry],
          ),
          observer,
        ),
      options,
    )
  }
}
