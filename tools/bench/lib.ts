// The parts of run.ts that need no Docker.

export type Processes = { rssKib: number; pssKib: number; peakKib: number; cpuSeconds: number }

// procScript prints the state of every process in a container except itself. It runs with sh in both images.
// A process can end while it runs, so a failed read is not an error.
export const procScript = `for p in /proc/[0-9]*; do
  [ "$p" = "/proc/$$" ] && continue
  stat=$(cat $p/stat 2>/dev/null) || continue
  echo "stat $stat"
  grep -E '^(Rss|Pss):' $p/smaps_rollup 2>/dev/null
  grep -E '^VmHWM:' $p/status 2>/dev/null
done; true`

const ticksPerSecond = 100 // USER_HZ of Linux on x86-64 and arm64

// parseProcesses adds up the output of procScript. The peak is the sum of the peaks of the processes.
export function parseProcesses(text: string): Processes {
  const sum = { rssKib: 0, pssKib: 0, peakKib: 0, cpuSeconds: 0 }
  let processes = 0
  for (const line of text.split('\n')) {
    if (line.startsWith('stat ')) {
      // The name of the process is in parentheses and can contain spaces. utime and stime are the 14th and 15th field.
      const fields = line.slice(line.lastIndexOf(')') + 2).split(' ')
      sum.cpuSeconds += (Number(fields[11]) + Number(fields[12])) / ticksPerSecond
      processes++
    }
    const memory = /^(Rss|Pss|VmHWM):\s+(\d+) kB/.exec(line)
    if (memory?.[1] === 'Rss') sum.rssKib += Number(memory[2])
    if (memory?.[1] === 'Pss') sum.pssKib += Number(memory[2])
    if (memory?.[1] === 'VmHWM') sum.peakKib += Number(memory[2])
  }
  if (!processes || Number.isNaN(sum.cpuSeconds)) throw new Error(`no process in: ${text.slice(0, 200)}`)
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
  const out = text.split(',').map(Number)
  if (!text || out.some((n) => !Number.isFinite(n) || n < min)) throw new Error(`--${name} must be numbers from ${min}`)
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
