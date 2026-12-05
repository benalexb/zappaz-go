import { existsSync } from 'node:fs'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'

const macChrome = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'

// CI installs a pinned Chrome and passes its path in CHROME_PATH, so a runner
// image update cannot change the browser under the tests.
const found =
  Bun.env.CHROME_PATH || Bun.which('google-chrome') || (existsSync(macChrome) ? macChrome : null)

// Browser tests skip on a machine without Chrome. In CI that would turn them
// into silent skips, so fail instead, as testdb does for PostgreSQL.
if (!found && Bun.env.CI === 'true')
  throw new Error('Chrome is required in CI: set CHROME_PATH or install google-chrome')

export const chrome: string | null = found

// Chrome creates DevToolsActivePort before it writes the port into it, so an
// empty file means "not yet", the same as a missing one.
export async function devToolsPort(profile: string) {
  for (let attempt = 0; attempt < 100; attempt++) {
    try {
      const port = (await readFile(join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0]
      if (port) return port
    } catch (error) {
      if (!(error instanceof Error && 'code' in error && error.code === 'ENOENT')) throw error
    }
    await Bun.sleep(50)
  }
  throw new Error('Chrome debugging port unavailable')
}
