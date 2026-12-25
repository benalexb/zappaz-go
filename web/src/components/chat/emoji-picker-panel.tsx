import * as Picker from 'emoji-picker-react/primitives'
import { useTranslation } from 'react-i18next'
import type { Locale } from '@/i18n/locales'

// Outside the component: the picker loads the data again when it receives another function.
const emojiData: Record<Locale, () => Promise<Picker.EmojiData>> = {
  en: () => import('emoji-picker-react/data/emojis-en').then((module) => module.default),
  'pt-BR': () => import('emoji-picker-react/data/emojis-pt').then((module) => module.default),
  es: () => import('emoji-picker-react/data/emojis-es').then((module) => module.default),
}

export default function EmojiPickerPanel({ onSelect }: { onSelect: (emoji: string) => void }) {
  const { t, i18n } = useTranslation(['chat', 'common'])
  return (
    <Picker.Root
      appearance="default"
      cssLayer="epr"
      emojiData={emojiData[i18n.language as Locale]}
      emojiStyle="native"
      suggestedEmojisMode="recent"
      categories={[
        { category: Picker.Categories.SUGGESTED, name: t('emoji.category.recent') },
        { category: Picker.Categories.SMILEYS_PEOPLE, name: t('emoji.category.people') },
        { category: Picker.Categories.ANIMALS_NATURE, name: t('emoji.category.nature') },
        { category: Picker.Categories.FOOD_DRINK, name: t('emoji.category.food') },
        { category: Picker.Categories.TRAVEL_PLACES, name: t('emoji.category.travel') },
        { category: Picker.Categories.ACTIVITIES, name: t('emoji.category.activities') },
        { category: Picker.Categories.OBJECTS, name: t('emoji.category.objects') },
        { category: Picker.Categories.SYMBOLS, name: t('emoji.category.symbols') },
        { category: Picker.Categories.FLAGS, name: t('emoji.category.flags') },
      ]}
      onEmojiClick={(data) => onSelect(data.emoji)}
      labels={{
        searchPlaceholder: t('emoji.search'),
        searchLabel: t('emoji.search'),
        searchClear: t('emoji.clearSearch'),
        searchResultsNone: t('emoji.none'),
        searchResultsOne: t('emoji.one'),
        searchResultsMany: t('emoji.many'),
        categoryNavigation: t('emoji.categories'),
        loading: t('emoji.loading'),
        loadingError: t('emoji.loadFailed'),
        retryLoading: t('common:retry'),
        skinToneNeutral: t('emoji.skinTone.neutral'),
        skinToneLight: t('emoji.skinTone.light'),
        skinToneMediumLight: t('emoji.skinTone.mediumLight'),
        skinToneMedium: t('emoji.skinTone.medium'),
        skinToneMediumDark: t('emoji.skinTone.mediumDark'),
        skinToneDark: t('emoji.skinTone.dark'),
      }}
      className="h-full w-full rounded-lg border-0 font-sans [--epr-bg-color:var(--popover)] [--epr-category-icon-active-color:var(--primary)] [--epr-category-icon-inactive-color:var(--muted-foreground)] [--epr-category-label-bg-color:var(--popover)] [--epr-category-label-text-color:var(--muted-foreground)] [--epr-emoji-size:30px] [--epr-focus-bg-color:var(--accent)] [--epr-font-family:var(--font-sans)] [--epr-highlight-color:var(--primary)] [--epr-hover-bg-color:var(--accent)] [--epr-picker-border-color:var(--border)] [--epr-picker-border-radius:var(--radius)] [--epr-search-border-color-active:var(--ring)] [--epr-search-border-color:var(--input)] [--epr-search-icon-color:var(--muted-foreground)] [--epr-search-input-bg-color-active:var(--background)] [--epr-search-input-bg-color:var(--background)] [--epr-search-input-border-radius:var(--radius)] [--epr-search-input-placeholder-color:var(--muted-foreground)] [--epr-search-input-text-color:var(--foreground)] [--epr-skin-tone-picker-menu-color:var(--popover)] [--epr-text-color:var(--foreground)] [&_[data-epr-part=category-label]]:text-xs [&_[data-epr-part=category-label]]:font-medium [&_[data-epr-part=category-label]]:normal-case [&_[data-epr-part=search-input]]:font-sans [&_[data-epr-part=search-input]]:text-sm [&_[data-epr-part=search]]:px-1 [&_[data-epr-part=search]]:pb-1"
    >
      <Picker.CategoryNav />
      <Picker.Search />
      <Picker.Viewport>
        <Picker.List />
        <Picker.Empty />
        <Picker.Loading />
        <Picker.LoadError />
      </Picker.Viewport>
    </Picker.Root>
  )
}
