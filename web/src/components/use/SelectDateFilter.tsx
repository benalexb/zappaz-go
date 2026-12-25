'use client'

import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { FormControl, FormField, FormItem, FormLabel } from '@/components/ui/form'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

export default function SelectDateFilter() {
  const { t } = useTranslation('usage')
  const { control } = useFormContext()

  return (
    <FormField
      control={control}
      name="dateFilter"
      render={({ field }) => (
        <FormItem>
          <FormLabel>{t('filters.date')}</FormLabel>
          <Select onValueChange={field.onChange} value={field.value || 'last-30-days'}>
            <FormControl>
              <SelectTrigger className="w-45">
                <SelectValue placeholder={t('filters.placeholder')} />
              </SelectTrigger>
            </FormControl>
            <SelectContent>
              <SelectGroup>
                <SelectLabel>{t('filters.period')}</SelectLabel>
                <SelectItem value="today">{t('range.today')}</SelectItem>
                <SelectItem value="yesterday">{t('range.yesterday')}</SelectItem>
                <SelectItem value="last-7-days">{t('range.lastDays', { days: 7 })}</SelectItem>
                <SelectItem value="last-30-days">{t('range.lastDays', { days: 30 })}</SelectItem>
                <SelectItem value="current-month">{t('range.currentMonth')}</SelectItem>
                <SelectItem value="last-60-days">{t('range.lastDays', { days: 60 })}</SelectItem>
                <SelectItem value="last-90-days">{t('range.lastDays', { days: 90 })}</SelectItem>
                <SelectItem value="last-180-days">{t('range.lastDays', { days: 180 })}</SelectItem>
                <SelectItem value="current-year">{t('range.currentYear')}</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormItem>
      )}
    />
  )
}
