import { activateLocale } from '../../src/i18n'
import bundle from '../../src/locales/pt-BR'

// Tests assert on the Portuguese text, while Bun and headless Chrome report English.
// bunfig.toml preloads this for `bun test`. A fixture that runs in a browser or in its own
// process does not see that preload, so it imports this file first.
activateLocale('pt-BR', bundle)
