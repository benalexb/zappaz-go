// The parts of run.ts that need no Docker.

export type Memory = { rssKib: number; pssKib: number; peakKib: number }

// procScript prints the memory of every process in a container except itself. It runs with sh in both images.
// A process can end while it runs, so a failed read is not an error.
export const procScript = `for p in /proc/[0-9]*; do
  [ "$p" = "/proc/$$" ] && continue
  grep -E '^(Rss|Pss):' $p/smaps_rollup 2>/dev/null
  grep -E '^VmHWM:' $p/status 2>/dev/null
done; true`

// cpuScript prints the CPU time of a container, in microseconds (cgroup v2) or nanoseconds (v1). Unlike the times in
// /proc, it has the processes that ended, such as closed database connections.
export const cpuScript = `if [ -f /sys/fs/cgroup/cpu.stat ]; then cat /sys/fs/cgroup/cpu.stat
else echo "usage_nsec $(cat /sys/fs/cgroup/cpuacct/cpuacct.usage)"; fi`

export function parseCpuSeconds(text: string): number {
  const found = /^usage_(usec|nsec) (\d+)$/m.exec(text)
  if (!found) throw new Error(`no CPU time in: ${text.slice(0, 200)}`)
  return Number(found[2]) / (found[1] === 'usec' ? 1e6 : 1e9)
}

// overloaded says whether the app finished later than the last message was due, by more than one slow message explains.
// Then the delay only shows how long the run was, and the memory says nothing about one more session.
export function overloaded(r: { rate: number; sessions: number; messages: number; seconds: number }): boolean {
  if (r.rate === 0) return false
  const lastDue = (r.messages / r.sessions - 1 / r.sessions) / r.rate
  return r.seconds > lastDue * 1.01 + 0.1
}

// parseMemory adds up the output of procScript. The peak is the sum of the peaks of the processes.
export function parseMemory(text: string): Memory {
  const sum = { rssKib: 0, pssKib: 0, peakKib: 0 }
  for (const line of text.split('\n')) {
    const memory = /^(Rss|Pss|VmHWM):\s+(\d+) kB/.exec(line)
    if (memory?.[1] === 'Rss') sum.rssKib += Number(memory[2])
    if (memory?.[1] === 'Pss') sum.pssKib += Number(memory[2])
    if (memory?.[1] === 'VmHWM') sum.peakKib += Number(memory[2])
  }
  if (!sum.pssKib || !sum.peakKib) throw new Error(`no memory in: ${text.slice(0, 200)}`)
  return sum
}

export function median(values: readonly number[]): number {
  if (!values.length) throw new Error('no values')
  const sorted = [...values].sort((a, b) => a - b)
  const middle = Math.floor(sorted.length / 2)
  return sorted.length % 2 ? sorted[middle] : (sorted[middle - 1] + sorted[middle]) / 2
}

// slope is the least-squares slope of y over x, such as the memory for each session.
export function slope(points: readonly { x: number; y: number }[]): number | null {
  if (new Set(points.map((p) => p.x)).size < 2) return null
  const meanX = points.reduce((sum, p) => sum + p.x, 0) / points.length
  const meanY = points.reduce((sum, p) => sum + p.y, 0) / points.length
  const above = points.reduce((sum, p) => sum + (p.x - meanX) * (p.y - meanY), 0)
  return above / points.reduce((sum, p) => sum + (p.x - meanX) ** 2, 0)
}

// alternate changes the first app in every round (ABBA), so that a machine that gets slower or faster over time does
// not favour one of them.
export function alternate<T>(apps: readonly T[], round: number): T[] {
  return round % 2 ? [...apps].reverse() : [...apps]
}

export function numbers(text: string, name: string, min: number): number[] {
  const parts = text.split(',')
  const out = parts.map(Number)
  if (parts.some((part) => !part.trim()) || out.some((n) => !Number.isFinite(n) || n < min)) throw new Error(`--${name} must be numbers from ${min}`)
  return out
}

export function whole(text: string, name: string, min: number): number[] {
  const out = numbers(text, name, min)
  if (out.some((n) => !Number.isInteger(n))) throw new Error(`--${name} must be whole numbers`)
  return out
}

// spread shows the median with the lowest and the highest value.
export function spread(values: readonly number[], digits: number): string {
  const show = (n: number) => n.toFixed(digits)
  if (values.length === 1) return show(values[0])
  return `${show(median(values))} (${show(Math.min(...values))} to ${show(Math.max(...values))})`
}

export function table(header: readonly string[], rows: readonly (readonly string[])[]): string {
  return [header, header.map(() => '---'), ...rows].map((row) => `| ${row.join(' | ')} |`).join('\n')
}
