'use client'

import { useAtomValue } from 'jotai'
import { ChartNoAxesCombined, MessageSquare } from 'lucide-react'
import { Suspense } from 'react'
import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { Area, AreaChart, CartesianGrid, XAxis } from 'recharts'
import { getSessionHistoryAtom } from '@/atoms/session'
import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import {
  type ChartConfig,
  ChartContainer,
  ChartTooltip,
  ChartTooltipContent,
} from '@/components/ui/chart'
import { Skeleton } from '@/components/ui/skeleton'
import { useFormat } from '@/hooks/use-format'
import { getDateRangeFromFilter } from '@/lib/utils/date-filter'

const dayAndMonth = { day: '2-digit', month: '2-digit' } as const

export function Chart() {
  const { t } = useTranslation(['usage', 'common'])
  const format = useFormat()
  const chartConfig = {
    desktop: { label: t('chart.messages'), color: 'var(--chart-1)' },
  } satisfies ChartConfig
  const { control } = useFormContext()
  const [sessionId, dateFilter = 'last-30-days'] = useWatch({
    control,
    name: ['sessionId', 'dateFilter'],
  })

  const { startDate, endDate, granularity } = getDateRangeFromFilter(dateFilter)

  // Without a session the id is empty, and the atom's `enabled` keeps the query from running.
  const historyAtom = getSessionHistoryAtom({
    id: sessionId || '',
    granularity,
    startDate,
    endDate,
  })

  const { data: response, isPending, isError, refetch } = useAtomValue(historyAtom)

  if (!sessionId) {
    return (
      <EmptyState
        icon={ChartNoAxesCombined}
        title={t('start.title')}
        description={t('start.description')}
      />
    )
  }

  if (isPending) return <Skeleton className="h-72 w-full rounded-lg sm:h-96" />

  if (isError) {
    return (
      <Card role="alert">
        <CardHeader>
          <CardTitle>{t('failed.title')}</CardTitle>
          <CardDescription>{t('failed.description')}</CardDescription>
        </CardHeader>
        <CardContent>
          <Button type="button" variant="outline" onClick={() => void refetch()}>
            {t('common:retry')}
          </Button>
        </CardContent>
      </Card>
    )
  }

  const total = response?.total || 0
  const rawData = response?.data || {}

  return (
    <Card className="bg-background">
      <CardHeader>
        <CardTitle>{t('chart.total', { total })}</CardTitle>
        <CardDescription>{t('chart.description')}</CardDescription>
      </CardHeader>
      <CardContent>
        {total === 0 ? (
          <EmptyState
            icon={MessageSquare}
            title={t('empty.title')}
            description={t('empty.description')}
            className="min-h-64 border-0 sm:min-h-72"
          />
        ) : (
          <ChartContainer config={chartConfig} className="h-72 w-full sm:h-96">
            <AreaChart
              accessibilityLayer
              data={Object.entries(rawData)
                .sort(([a], [b]) => new Date(a).getTime() - new Date(b).getTime())
                .map(([date, messages]) => ({
                  date,
                  desktop: messages.length,
                }))}
              margin={{ left: 12, right: 12 }}
            >
              <CartesianGrid vertical={false} />
              <XAxis
                dataKey="date"
                tickLine={false}
                axisLine={false}
                tickMargin={8}
                tickFormatter={(value) => format.date(value, dayAndMonth)}
              />
              <ChartTooltip
                cursor={false}
                content={<ChartTooltipContent indicator="line" />}
                labelFormatter={(label) => format.date(label as string, dayAndMonth)}
              />
              <Area
                dataKey="desktop"
                type="natural"
                fill={chartConfig.desktop.color}
                fillOpacity={0.2}
                stroke={chartConfig.desktop.color}
              />
            </AreaChart>
          </ChartContainer>
        )}
      </CardContent>
    </Card>
  )
}

export const UseChart = () => {
  return (
    <Suspense fallback={<Skeleton className="h-72 w-full rounded-lg sm:h-96" />}>
      <Chart />
    </Suspense>
  )
}
