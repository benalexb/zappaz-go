import { mkdtemp } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

// Fixtures live under the OS temp directory, outside the repository, so spawned
// runtimes do not load web/.env, bunfig or tsconfig. TMPDIR moves them, for
// example into a sandbox that only allows writes below one directory.
export const tempPath = (name: string) => join(tmpdir(), `zappaz-${name}`)

export const tempDir = (prefix: string) => mkdtemp(tempPath(`${prefix}-`))
