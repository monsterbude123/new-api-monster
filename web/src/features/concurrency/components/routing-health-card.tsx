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
import { CircleHelp } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Bar,
  BarChart,
  CartesianGrid,
  Line,
  LineChart,
  XAxis,
  YAxis,
} from 'recharts'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  ChartContainer,
  ChartLegend,
  ChartLegendContent,
  ChartTooltip,
  ChartTooltipContent,
  type ChartConfig,
} from '@/components/ui/chart'
import {
  Table,
  TableBody,
  TableCell,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

import { useChannelRoutingHealth } from '../hooks/use-channel-routing-health'
import {
  sortRows,
  useColumnSort,
  type ColumnSortState,
} from '../hooks/use-column-sort'
import {
  formatRoutingHealthRow,
  formatWindowLabel,
  type ChannelRoutingHealthRow,
} from '../lib/concurrency-transform'
import { SortableTableHead } from './sortable-table-head'

const COLUMN_COUNT = 10

type RoutingView = 'list' | 'bars' | 'lines'

type ChartMetric = 'req' | 'tokens'

type RoutingSortKey =
  | 'channel'
  | 'model'
  | 'samples'
  | 'success'
  | 'latency'
  | 'firstChunk'
  | 'reqPerMin'
  | 'tokensPerSec'
  | 'multiplier'
  | 'lastSample'

// The line view draws at most this many (channel·model) series — beyond
// that a chart reads as spaghetti; ranking keeps the loudest pairs visible.
const LINE_SERIES_CAP = 8

// Theme chart palette cycled for series beyond five.
const SERIES_PALETTE = [
  'var(--chart-1)',
  'var(--chart-2)',
  'var(--chart-3)',
  'var(--chart-4)',
  'var(--chart-5)',
]

// Filled multiplier chips (Variant E): boosted >1 green, inactive =1 muted,
// penalised <1 amber — the displayed number itself is unchanged. Chip text
// stays foreground-on-tint: the small semantic tokens miss WCAG AA 4.5:1
// on their own /10 tint at 12px in the light theme; the tint carries tone.
const MULTIPLIER_CHIP: Record<'boosted' | 'inactive' | 'penalised', string> = {
  boosted: 'border-success/40 bg-success/10 text-foreground',
  inactive: 'border-border bg-muted text-muted-foreground',
  penalised: 'border-warning/40 bg-warning/10 text-foreground',
}

function routingSortValue(
  row: ChannelRoutingHealthRow,
  key: RoutingSortKey
): number | string {
  switch (key) {
    case 'channel':
      return row.ChannelName || `#${row.ChannelID}`
    case 'model':
      return row.Model
    case 'samples':
      return row.Samples
    case 'success':
      return row.SuccessEWMA
    case 'latency':
      return row.LatencyEWMA
    case 'firstChunk':
      return row.FirstChunkEWMA ?? 0
    case 'reqPerMin':
      return row.reqPerMin ?? 0
    case 'tokensPerSec':
      return row.tokensPerSec ?? 0
    case 'multiplier':
      return row.Multiplier
    default:
      // RFC3339 sorts chronologically as a plain string.
      return row.LastSampleAt
  }
}

/**
 * Channel load card (EWMA routing): one row per (channel, model) pair from
 * GET /api/concurrency/routing-health — sample count, success/latency/first-
 * chunk EWMAs, the effective weight multiplier, the last sample time, plus
 * the WINDOWED relay throughput (responded req/min and completion tokens/s
 * aggregated from consume logs). `windowSeconds` comes from the page window
 * (undefined = rolling 15m); only the throughput columns depend on it, the
 * EWMA columns stay live state polled every 3s.
 *
 * Three views: the sortable table (list), a horizontal bar chart of the
 * windowed throughput (bars, metric switchable), and per-(channel·model)
 * lines over windowed time buckets (lines). Rows render in full in the
 * list (the data set is channel × model, tiny); sorting is client-side.
 */
export function RoutingHealthCard(props: { windowSeconds?: number }) {
  const { t } = useTranslation()
  const query = useChannelRoutingHealth(props.windowSeconds)
  const rows = useMemo(() => query.data?.rows ?? [], [query.data])
  const series = useMemo(() => query.data?.series ?? [], [query.data])
  const windowLabel = formatWindowLabel(props.windowSeconds ?? 900)

  const [view, setView] = useState<RoutingView>('list')
  const [metric, setMetric] = useState<ChartMetric>('req')
  const { sort, toggleSort } = useColumnSort<RoutingSortKey>({
    key: 'reqPerMin',
    dir: 'desc',
  })

  const sortedRows = useMemo(
    () => sortRows(rows, sort, routingSortValue),
    [rows, sort]
  )

  let emptyMessage: string | null = null
  if (query.isError) {
    emptyMessage = t('Failed to load')
  } else if (rows.length === 0) {
    emptyMessage = t('No routing health samples yet.')
  }

  // Bars: the same rows as the table, labeled per (channel·model) pair.
  const metricLabel = metric === 'req' ? t('Req/min') : t('Tokens/s')
  const barData = useMemo(
    () =>
      sortedRows.map((row) => ({
        name: `${row.ChannelName || `#${row.ChannelID}`}·${row.Model}`,
        value:
          metric === 'req' ? (row.reqPerMin ?? 0) : (row.tokensPerSec ?? 0),
      })),
    [sortedRows, metric]
  )

  // Lines: fold the bucketed series into one row per bucket with one column
  // per kept pair, so recharts renders one <Line> per (channel·model).
  const lineData = useMemo(() => {
    const totals = new Map<string, number>()
    for (const point of series) {
      const key = `${point.channelId}|${point.modelName}`
      totals.set(key, (totals.get(key) ?? 0) + point.reqPerMin)
    }
    const kept = [...totals.entries()]
      .sort((a, b) => b[1] - a[1])
      .slice(0, LINE_SERIES_CAP)
      .map(([key]) => key)
    const keptSet = new Set(kept)
    const timeline = new Map<number, Record<string, number>>()
    const labels = new Map<string, string>()
    for (const point of series) {
      const key = `${point.channelId}|${point.modelName}`
      if (!labels.has(key)) {
        labels.set(
          key,
          `${point.channelName || `#${point.channelId}`}·${point.modelName}`
        )
      }
      if (!keptSet.has(key)) continue
      const row = timeline.get(point.bucketStart) ?? { t: point.bucketStart }
      row[key] = metric === 'req' ? point.reqPerMin : point.tokensPerSec
      timeline.set(point.bucketStart, row)
    }
    const data = [...timeline.values()].sort((a, b) => a.t - b.t)
    return {
      data,
      pairs: kept.map((key) => ({ key, label: labels.get(key) ?? key })),
      truncated: totals.size > LINE_SERIES_CAP,
    }
  }, [series, metric])

  const lineConfig: ChartConfig = {}
  for (const [i, pair] of lineData.pairs.entries()) {
    lineConfig[pair.key] = {
      label: pair.label,
      color: SERIES_PALETTE[i % SERIES_PALETTE.length],
    }
  }

  return (
    <Card className='h-full min-h-0'>
      <CardHeader className='flex flex-row flex-wrap items-center justify-between gap-2 space-y-0'>
        <div className='flex flex-wrap items-center gap-2'>
          <CardTitle>{t('Channel load (EWMA routing)')}</CardTitle>
          <Badge variant='outline' className='text-muted-foreground gap-1.5'>
            <span
              aria-hidden='true'
              className='live-dot bg-success text-success size-1.5 shrink-0 rounded-full'
            />
            {t('Live · 3s poll')} · {windowLabel}
          </Badge>
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          {view !== 'list' && (
            <div className='border-border/60 flex items-center overflow-hidden rounded-md border'>
              <Button
                variant={metric === 'req' ? 'secondary' : 'ghost'}
                size='sm'
                className='h-7 px-2 text-xs'
                onClick={() => setMetric('req')}
              >
                {t('Req/min')}
              </Button>
              <Button
                variant={metric === 'tokens' ? 'secondary' : 'ghost'}
                size='sm'
                className='h-7 px-2 text-xs'
                onClick={() => setMetric('tokens')}
              >
                {t('Tokens/s')}
              </Button>
            </div>
          )}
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
            <Button
              variant={view === 'lines' ? 'secondary' : 'ghost'}
              size='sm'
              className='h-7 px-2 text-xs'
              onClick={() => setView('lines')}
            >
              {t('Line chart')}
            </Button>
          </div>
        </div>
      </CardHeader>
      <CardContent className='flex min-h-0 flex-1 flex-col overflow-hidden'>
        <RoutingViewBody
          view={view}
          rows={sortedRows}
          sort={sort}
          onToggleSort={toggleSort}
          emptyMessage={emptyMessage}
          barData={barData}
          lineData={lineData}
          lineConfig={lineConfig}
          metricLabel={metricLabel}
        />
      </CardContent>
    </Card>
  )
}

/** 列表 / 图表 / 图线 视图主体：行数据已经过排序。 */
function RoutingViewBody(props: {
  view: RoutingView
  rows: ChannelRoutingHealthRow[]
  sort: ColumnSortState<RoutingSortKey>
  onToggleSort: (key: RoutingSortKey) => void
  emptyMessage: string | null
  barData: { name: string; value: number }[]
  lineData: {
    data: Record<string, number>[]
    pairs: { key: string; label: string }[]
    truncated: boolean
  }
  lineConfig: ChartConfig
  metricLabel: string
}) {
  const { t } = useTranslation()
  if (props.view === 'list') {
    return (
      <RoutingHealthTable
        rows={props.rows}
        sort={props.sort}
        onToggleSort={props.onToggleSort}
        emptyMessage={props.emptyMessage}
      />
    )
  }
  if (props.view === 'bars') {
    if (props.rows.length === 0 && props.emptyMessage) {
      return <ChartPlaceholder message={props.emptyMessage} />
    }
    return (
      <ChartContainer
        config={{
          value: { label: props.metricLabel, color: 'var(--chart-1)' },
        }}
        className='aspect-auto h-full min-h-[160px] w-full'
      >
        <BarChart
          data={props.barData}
          layout='vertical'
          margin={{ top: 4, right: 16, left: 8, bottom: 0 }}
        >
          <CartesianGrid horizontal={false} strokeDasharray='3 3' />
          <XAxis type='number' tickLine={false} axisLine={false} />
          <YAxis
            type='category'
            dataKey='name'
            width={150}
            tickLine={false}
            axisLine={false}
            tickFormatter={(v: string) =>
              v.length > 18 ? `${v.slice(0, 17)}…` : v
            }
          />
          <ChartTooltip content={<ChartTooltipContent />} />
          <Bar
            dataKey='value'
            fill='var(--color-value)'
            isAnimationActive={false}
          />
        </BarChart>
      </ChartContainer>
    )
  }
  // 图线视图：不足两个桶构不成线——给收集中占位（保持图表盒子不闪跳）。
  if (props.lineData.data.length < 2) {
    return (
      <ChartPlaceholder
        message={props.emptyMessage ?? t('Collecting samples…')}
      />
    )
  }
  return (
    <>
      {props.lineData.truncated && (
        <p className='text-muted-foreground mb-1 text-xs'>
          {t('Only the top {{n}} channel·model pairs are drawn.', {
            n: LINE_SERIES_CAP,
          })}
        </p>
      )}
      <ChartContainer
        config={props.lineConfig}
        className='aspect-auto h-full min-h-[160px] w-full'
      >
        <LineChart
          data={props.lineData.data}
          margin={{ top: 8, right: 8, left: -14, bottom: 0 }}
        >
          <CartesianGrid vertical={false} strokeDasharray='3 3' />
          <XAxis
            dataKey='t'
            tickLine={false}
            axisLine={false}
            minTickGap={48}
            tickFormatter={(v: number) => {
              const d = new Date(v * 1000)
              const pad = (n: number) => String(n).padStart(2, '0')
              return `${pad(d.getHours())}:${pad(d.getMinutes())}`
            }}
          />
          <YAxis
            allowDecimals={false}
            tickLine={false}
            axisLine={false}
            width={36}
          />
          <ChartTooltip content={<ChartTooltipContent />} />
          <ChartLegend content={<ChartLegendContent />} />
          {props.lineData.pairs.map((pair, i) => (
            <Line
              key={pair.key}
              dataKey={pair.key}
              name={pair.label}
              type='monotone'
              stroke={SERIES_PALETTE[i % SERIES_PALETTE.length]}
              strokeWidth={2}
              dot={false}
              connectNulls
              isAnimationActive={false}
            />
          ))}
        </LineChart>
      </ChartContainer>
    </>
  )
}

/** Centered placeholder that keeps the chart's box so the card never jumps. */
function ChartPlaceholder(props: { message: string }) {
  return (
    <div className='text-muted-foreground flex h-full min-h-[160px] w-full items-center justify-center text-sm'>
      {props.message}
    </div>
  )
}

/** The sortable table view; rows are pre-sorted by the card. */
function RoutingHealthTable(props: {
  rows: ChannelRoutingHealthRow[]
  sort: ColumnSortState<RoutingSortKey>
  onToggleSort: (key: RoutingSortKey) => void
  emptyMessage: string | null
}) {
  const { t } = useTranslation()
  return (
    <div className='min-h-0 flex-1 overflow-y-auto'>
      <Table>
        <TableHeader className='[&_th]:bg-background [&_th]:sticky [&_th]:top-0'>
          <TableRow>
            <SortableTableHead
              label={t('Channel')}
              sortKey='channel'
              sort={props.sort}
              onToggle={props.onToggleSort}
            />
            <SortableTableHead
              label={t('Model')}
              sortKey='model'
              sort={props.sort}
              onToggle={props.onToggleSort}
            />
            <SortableTableHead
              label={t('Samples')}
              sortKey='samples'
              sort={props.sort}
              onToggle={props.onToggleSort}
              alignRight
            />
            <SortableTableHead
              label={t('Success rate')}
              sortKey='success'
              sort={props.sort}
              onToggle={props.onToggleSort}
              alignRight
            />
            <SortableTableHead
              label={t('Latency EWMA (ms)')}
              sortKey='latency'
              sort={props.sort}
              onToggle={props.onToggleSort}
              alignRight
            />
            <SortableTableHead
              label={t('First chunk (ms)')}
              sortKey='firstChunk'
              sort={props.sort}
              onToggle={props.onToggleSort}
              alignRight
            />
            <SortableTableHead
              label={t('Req/min')}
              sortKey='reqPerMin'
              sort={props.sort}
              onToggle={props.onToggleSort}
              alignRight
            />
            <SortableTableHead
              label={t('Tokens/s')}
              sortKey='tokensPerSec'
              sort={props.sort}
              onToggle={props.onToggleSort}
              alignRight
            />
            <SortableTableHead
              label={t('Multiplier')}
              sortKey='multiplier'
              sort={props.sort}
              onToggle={props.onToggleSort}
              alignRight
              help={
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <CircleHelp
                        role='img'
                        aria-label={t(
                          'Multiplier: 1.0 = inactive (channel has no slot with concurrency_limit>0, or under 10 samples while warming up); >1 boosted, <1 penalised, range [0.2, 5.0].'
                        )}
                        className='text-muted-foreground size-3 cursor-help'
                      />
                    }
                  />
                  <TooltipContent className='max-w-80'>
                    {t(
                      'Multiplier: 1.0 = inactive (channel has no slot with concurrency_limit>0, or under 10 samples while warming up); >1 boosted, <1 penalised, range [0.2, 5.0].'
                    )}
                  </TooltipContent>
                </Tooltip>
              }
            />
            <SortableTableHead
              label={t('Last sample')}
              sortKey='lastSample'
              sort={props.sort}
              onToggle={props.onToggleSort}
            />
          </TableRow>
        </TableHeader>
        <TableBody>
          {props.emptyMessage ? (
            <TableRow>
              <TableCell
                colSpan={COLUMN_COUNT}
                className='text-muted-foreground py-8 text-center'
              >
                {props.emptyMessage}
              </TableCell>
            </TableRow>
          ) : (
            props.rows.map((row) => {
              const display = formatRoutingHealthRow(row)
              let chip = MULTIPLIER_CHIP.inactive
              if (row.Multiplier > 1) {
                chip = MULTIPLIER_CHIP.boosted
              } else if (row.Multiplier < 1) {
                chip = MULTIPLIER_CHIP.penalised
              }
              // 首包延迟告警色：>5s 琥珀（大上下文 prefill 排队），
              // >30s 红（进入客户端看门狗区间，阻塞实证）。
              let ttftTone = 'text-muted-foreground'
              if (display.firstChunkMs !== '-') {
                const ms = Number(display.firstChunkMs)
                if (ms > 30000) {
                  ttftTone = 'text-destructive font-semibold'
                } else if (ms > 5000) {
                  ttftTone = 'text-warning font-semibold'
                }
              }
              return (
                <TableRow key={`${row.ChannelID}:${row.Model}`}>
                  <TableCell>
                    {/* Long channel names truncate inside the fixed
                        column and keep the full name in the tooltip. */}
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <span className='flex max-w-44 items-center gap-1.5'>
                            <span className='truncate'>
                              {row.ChannelName ||
                                t('Channel #{{id}}', {
                                  id: row.ChannelID,
                                })}
                            </span>
                            {row.ChannelName && (
                              <span className='text-muted-foreground/70 shrink-0 font-mono text-[10px]'>
                                #{row.ChannelID}
                              </span>
                            )}
                          </span>
                        }
                      >
                        <TooltipContent className='max-w-72 break-all'>
                          {row.ChannelName ||
                            t('Channel #{{id}}', { id: row.ChannelID })}
                        </TooltipContent>
                      </TooltipTrigger>
                    </Tooltip>
                  </TableCell>
                  <TableCell>
                    <span className='font-mono text-xs'>{row.Model}</span>
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    {row.Samples}
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    {display.successRate}
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    {display.latencyMs}
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    <span className={ttftTone}>{display.firstChunkMs}</span>
                  </TableCell>
                  <TableCell
                    className='text-right tabular-nums'
                    title={t(
                      'Responded requests per minute over the selected window.'
                    )}
                  >
                    {display.reqPerMin}
                  </TableCell>
                  <TableCell
                    className='text-right tabular-nums'
                    title={t(
                      'Completion tokens per second over the selected window.'
                    )}
                  >
                    {display.tokensPerSec}
                  </TableCell>
                  <TableCell className='text-right'>
                    <span
                      className={cn(
                        'inline-flex h-5 min-w-13 items-center justify-center rounded-md border px-1.5 text-xs font-semibold tabular-nums',
                        chip
                      )}
                    >
                      {display.multiplier}
                    </span>
                  </TableCell>
                  <TableCell className='text-muted-foreground tabular-nums'>
                    {display.lastSampleAt}
                  </TableCell>
                </TableRow>
              )
            })
          )}
        </TableBody>
      </Table>
    </div>
  )
}
