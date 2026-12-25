// Language of offline.html. The app's modules may be missing offline, so this repeats
// resolveLocale and localeStorageKey from src/i18n/locales.ts. A test compares the two.
;(() => {
  const titles = {
    en: 'You are offline · Zappaz',
    'pt-BR': 'Sem conexão · Zappaz',
    es: 'Sin conexión · Zappaz',
  }
  const byLanguage = { en: 'en', pt: 'pt-BR', es: 'es' }
  let locale
  try {
    locale = localStorage.getItem('zappaz-locale')
  } catch {
    // Storage is blocked: use the browser's languages.
  }
  if (!Object.hasOwn(titles, locale ?? '')) {
    const language = navigator.languages
      .map((tag) => tag.toLowerCase().split('-')[0])
      .find((tag) => Object.hasOwn(byLanguage, tag))
    locale = byLanguage[language ?? 'en']
  }
  document.documentElement.lang = locale
  document.title = titles[locale]
})()
