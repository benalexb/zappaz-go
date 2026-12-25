'use client'

import { useFormContext } from 'react-hook-form'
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
  const { control } = useFormContext()

  return (
    <FormField
      control={control}
      name="dateFilter"
      render={({ field }) => (
        <FormItem>
          <FormLabel>Data</FormLabel>
          <Select onValueChange={field.onChange} value={field.value || 'last-30-days'}>
            <FormControl>
              <SelectTrigger className="w-45">
                <SelectValue placeholder="Selecione um período" />
              </SelectTrigger>
            </FormControl>
            <SelectContent>
              <SelectGroup>
                <SelectLabel>Período</SelectLabel>
                <SelectItem value="today">Hoje</SelectItem>
                <SelectItem value="yesterday">Ontem</SelectItem>
                <SelectItem value="last-7-days">Últimos 7 dias</SelectItem>
                <SelectItem value="last-30-days">Últimos 30 dias</SelectItem>
                <SelectItem value="current-month">Mês atual</SelectItem>
                <SelectItem value="last-60-days">Últimos 60 dias</SelectItem>
                <SelectItem value="last-90-days">Últimos 90 dias</SelectItem>
                <SelectItem value="last-180-days">Últimos 180 dias</SelectItem>
                <SelectItem value="current-year">Ano atual</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormItem>
      )}
    />
  )
}
