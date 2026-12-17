/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from 'recharts'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  ChartContainer,
  ChartLegend,
  ChartLegendContent,
  ChartTooltip,
  ChartTooltipContent,
} from '@/components/ui/chart'
import { cn } from '@/lib/utils'

import type { ConcurrencyScopeSnapshot } from '../lib/concurrency-transform'
import { ScopeTable } from './scope-table'

interface BucketsCardProps {
  isLive: boolean
  /** Live scopes or the window's membership merged with live values. */
  scopes: ConcurrencyScopeSnapshot[]
  /** Buckets currently over their cap (drives the outline badge). */
  overCap: number
  /** History-fetch state; only surfaces while a window is selected. */
  loading: boolean
}

/**
 * Card wrapping the per-scope bucket table (list view, column-sortable) and
 * the current-vs-limit bar chart view. Window state comes from
 * the page (useConcurrencyWindow).
 */
export function BucketsCard(props: BucketsCardProps) {
  const { t } = useTranslation()
  const [view, setView] = useState<'list' | 'bars'>('list')
  const chartData = props.scopes.map((s) => ({
    name: `${(s.subjectName || `#${s.subjectId}`).slice(0, 14)}·${s.model}`,
    current: s.current,
    limit: s.limit,
  }))
  return (
    <Card className='h-full min-h-0'>
      <CardHeader className='flex flex-row flex-wrap items-center justify-between gap-2 space-y-0'>
        <div className='flex flex-wrap items-center gap-2'>
          <CardTitle>
            {props.isLive
              ? t('Active concurrency buckets')
              : t('Buckets in the window')}
          </CardTitle>
          <Badge
            variant='outline'
            className={cn(
              'tabular-nums',
              props.overCap > 0
                ? 'border-destructive/40 bg-destructive/10 text-foreground'
                : 'border-border bg-muted/40 text-muted-foreground'
            )}
          >
            {t('{{n}} over cap', { n: props.overCap })}
          </Badge>
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <span className='text-muted-foreground text-xs'>
            {t('Click a column header to sort.')}
          </span>
          <div className='border-border/60 flex items-center overflow-hidden rounded-md border'>
            <Button
              variant={view === 'list' ? 'secondary' : 'ghost'}
              size='sm'
              className='h-7 px-2 text-xs'
              onClick={() => setView('list')}
            >
              {t('List')}
            </Button>
            <Button
              variant={view === 'bars' ? 'secondary' : 'ghost'}
              size='sm'
              className='h-7 px-2 text-xs'
              onClick={() => setView('bars')}
            >
              {t('Bar chart')}
            </Button>
          </div>
        </div>
      </CardHeader>
      <CardContent className='min-h-0 flex-1 overflow-hidden'>
        {view === 'list' ? (
          <ScopeTable
            scopes={props.scopes}
            windowed={!props.isLive}
            loading={!props.isLive && props.loading}
          />
        ) : (
          <BucketsChartBody loading={props.loading} data={chartData} />
        )}
      </CardContent>
    </Card>
  )
}

/** 桶列表的柱状视图：current 与 limit 双条（limit=0 的无限桶不画 limit 条）。 */
function BucketsChartBody(props: {
  loading: boolean
  data: { name: string; current: number; limit: number }[]
}) {
  const { t } = useTranslation()
  if (props.data.length === 0) {
    return (
      <div className='text-muted-foreground flex h-full min-h-[160px] w-full items-center justify-center text-sm'>
        {props.loading
          ? t('Collecting samples…')
          : t('No active concurrency buckets right now.')}
      </div>
    )
  }
  return (
    <ChartContainer
      config={{
        current: { label: t('Current'), color: 'var(--chart-1)' },
        limit: { label: t('Limit'), color: 'var(--chart-2)' },
      }}
      className='aspect-auto h-full min-h-[160px] w-full'
    >
      <BarChart
        data={props.data}
        layout='vertical'
        margin={{ top: 4, right: 16, left: 8, bottom: 0 }}
      >
        <CartesianGrid horizontal={false} strokeDasharray='3 3' />
        <XAxis
          type='number'
          allowDecimals={false}
          tickLine={false}
          axisLine={false}
        />
        <YAxis
          type='category'
          dataKey='name'
          width={140}
          tickLine={false}
          axisLine={false}
          tickFormatter={(v: string) =>
            v.length > 17 ? `${v.slice(0, 16)}…` : v
          }
        />
        <ChartTooltip content={<ChartTooltipContent />} />
        <ChartLegend content={<ChartLegendContent />} />
        <Bar
          dataKey='current'
          fill='var(--color-current)'
          isAnimationActive={false}
        />
        <Bar
          dataKey='limit'
          fill='var(--color-limit)'
          isAnimationActive={false}
        />
      </BarChart>
    </ChartContainer>
  )
}
