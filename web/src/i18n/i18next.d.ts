import 'i18next'
import type en from '@/locales/en'

// Typed keys: a key that is not in the English catalog fails tsc.
declare module 'i18next' {
  interface CustomTypeOptions {
    defaultNS: 'common'
    resources: (typeof en)['catalog']
  }
}
