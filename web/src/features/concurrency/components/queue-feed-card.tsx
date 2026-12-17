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
import { ArrowDown, ArrowUp, Settings2 } from 'lucide-react'
import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react'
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
  ChartTooltip,
  ChartTooltipContent,
} from '@/components/ui/chart'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import dayjs from '@/lib/dayjs'
import { cn } from '@/lib/utils'

import type { SortDir } from '../hooks/use-column-sort'
import type { QueueFeedEntry } from '../lib/concurrency-transform'
import { QueueSettingsCard } from './queue-settings-card'

// ONE wall-clock ticker for the whole card: every row's live duration
// derives from this single 1s tick. One interval per card (never per row),
// cleared on unmount — the resource contract for this card.
const TICK_MS = 1000

type FeedStatus = 'queued' | 'processing' | 'finished' | 'rejected'

const STATUS_CHIP: Record<FeedStatus, string> = {
  queued: 'border-warning/40 bg-warning/10 text-foreground',
  processing: 'border-primary/40 bg-primary/10 text-foreground',
  finished: 'border-success/40 bg-success/10 text-foreground',
  rejected: 'border-destructive/40 bg-destructive/10 text-destructive',
}

function statusOf(entry: QueueFeedEntry): FeedStatus {
  if (entry.endedAt > 0) {
    return entry.outcome === 'done' ? 'finished' : 'rejected'
  }
  return entry.startedAt > 0 ? 'processing' : 'queued'
}

function formatClock(ms: number): string {
  return dayjs(ms).format('HH:mm:ss')
}

function formatElapsed(fromMs: number, nowMs: number): string {
  const s = Math.max(0, Math.round((nowMs - fromMs) / 1000))
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m${s % 60}s`
}

function formatDuration(startedAt: number, endedAt: number): string {
  const s = Math.round((endedAt - startedAt) / 1000)
  return s < 1 ? '<1s' : `${s}s`
}

type FeedDim = 'all' | 'model' | 'token' | 'channel'

type FeedView = 'list' | 'bars' | 'lines'

// The bar view draws at most this many rows (the ring holds 50; beyond ~20
// bars the chart stops being readable — the table stays the full view).
const FEED_BAR_CAP = 20

// 队列播报主卡：标签筛选（维度标签 → 值标签两级，点选即筛）+
// 排序恒为「最久在最前」（可翻转；运行中的行实时时长也会增长重排）+
// 列表 / 图表 / 图线 三视图（筛选对三种视图同样生效）。
export function QueueFeedCard(props: { entries?: QueueFeedEntry[] }) {
  const { t } = useTranslation()
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [now, setNow] = useState(() => Date.now())
  const [statusMode, setStatusMode] = useState<'stuck' | 'all'>('stuck')
  const [dim, setDim] = useState<FeedDim>('all')
  const [dimValue, setDimValue] = useState('')
  const [view, setView] = useState<FeedView>('list')
  const [sortDir, setSortDir] = useState<SortDir>('desc')
  const entries = useMemo(() => props.entries ?? [], [props.entries])

  useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), TICK_MS)
    return () => window.clearInterval(id)
  }, [])

  // Duration key of a row: wall clock for rows still running, the total
  // relay time for settled ones. Stable via useCallback so the memos below
  // can depend on it without re-firing every render.
  const durOf = useCallback(
    (entry: QueueFeedEntry) =>
      (entry.endedAt > 0 ? entry.endedAt : now) -
      (entry.startedAt > 0 ? entry.startedAt : entry.enqueuedAt),
    [now]
  )

  const dimValueOf = useCallback(
    (entry: QueueFeedEntry): string => {
      if (dim === 'model') return entry.model
      if (dim === 'token') return entry.tokenName
      if (dim === 'channel') {
        return (
          entry.channelName ||
          (entry.channelId > 0 ? `#${entry.channelId}` : '')
        )
      }
      return ''
    },
    [dim]
  )

  // 值标签：当前维度下的去重值（带行数），按行数倒序。
  const valueTags = useMemo(() => {
    if (dim === 'all') return []
    const counts = new Map<string, number>()
    for (const entry of entries) {
      const v = dimValueOf(entry)
      if (v === '') continue
      counts.set(v, (counts.get(v) ?? 0) + 1)
    }
    return [...counts.entries()]
      .map(([v, c]) => ({ v, c }))
      .sort((a, b) => b.c - a.c)
  }, [entries, dim, dimValueOf])

  const rows = useMemo(() => {
    // 滞留视图（默认）：只保留还在排队/处理中的请求——滞留 = 高价值诊断对象；
    // 全部视图：追加已结束的行。两种视图都先套值标签过滤，再按持续时长
    // 排序（默认降序 = 最久在最前；运行中的行时长随 now 增长，会实时重排）。
    const base =
      statusMode === 'stuck' ? entries.filter((e) => e.endedAt === 0) : entries
    const filtered =
      dim === 'all' || dimValue === ''
        ? base
        : base.filter((e) => dimValueOf(e) === dimValue)
    return [...filtered].sort((a, b) =>
      sortDir === 'desc' ? durOf(b) - durOf(a) : durOf(a) - durOf(b)
    )
  }, [entries, statusMode, dim, dimValue, dimValueOf, sortDir, durOf])

  // 图表视图数据：行已按时长排序/过滤，柱状取前 FEED_BAR_CAP 条（#id 后缀
  // 保证同名密钥不合并类别）；折线按入队时刻展开（x=入队, y=实时时长）。
  const barData = useMemo(
    () =>
      rows.slice(0, FEED_BAR_CAP).map((entry) => ({
        name: `${(entry.tokenName || `Key #${entry.tokenId}`).slice(0, 14)}·${entry.id}`,
        value: Math.max(1, Math.round(durOf(entry) / 1000)),
      })),
    [rows, durOf]
  )
  const lineData = useMemo(
    () =>
      [...rows]
        .sort((a, b) => a.enqueuedAt - b.enqueuedAt)
        .map((entry) => ({
          t: entry.enqueuedAt,
          dur: Math.max(1, Math.round(durOf(entry) / 1000)),
        })),
    [rows, durOf]
  )

  const emptyMessage =
    statusMode === 'stuck'
      ? t('No stuck requests right now.')
      : t('No requests have passed the concurrency gate yet.')

  return (
    <>
      <Card className='h-full min-h-0'>
        <CardHeader className='flex flex-row flex-wrap items-center justify-between gap-2 space-y-0'>
          <div className='flex flex-wrap items-center gap-2'>
            <CardTitle>{t('Request queue feed')}</CardTitle>
            <Badge
              variant='outline'
              className={cn(
                'gap-1.5 px-1.5',
                entries.some((e) => e.endedAt === 0)
                  ? 'text-foreground border-primary/40 bg-primary/10'
                  : 'text-muted-foreground'
              )}
            >
              {t('Queued')}+{t('Processing')}:{' '}
              {entries.filter((e) => e.endedAt === 0).length}
            </Badge>
          </div>
          <div className='flex flex-wrap items-center gap-2'>
            {/* 列表 / 图表 / 图线 视图切换（筛选对三种视图同样生效）。 */}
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
            {/* 时长排序方向：降序 = 最久在前（默认），升序 = 最短在前。 */}
            <Button
              variant='ghost'
              size='sm'
              className='text-muted-foreground h-7 w-7 px-0'
              aria-label={
                sortDir === 'desc'
                  ? t('Sorted by duration, longest first')
                  : t('Sorted by duration, shortest first')
              }
              title={
                sortDir === 'desc'
                  ? t('Sorted by duration, longest first')
                  : t('Sorted by duration, shortest first')
              }
              onClick={() =>
                setSortDir((current) => (current === 'desc' ? 'asc' : 'desc'))
              }
            >
              {sortDir === 'desc' ? (
                <ArrowDown aria-hidden='true' className='size-3.5' />
              ) : (
                <ArrowUp aria-hidden='true' className='size-3.5' />
              )}
            </Button>
            {/* 滞留中（默认）/ 全部 状态切换。 */}
            <div
              role='group'
              aria-label={t('Status filter')}
              className='border-border/60 flex items-center overflow-hidden rounded-md border'
            >
              <Button
                variant={statusMode === 'stuck' ? 'secondary' : 'ghost'}
                size='sm'
                className='h-7 px-2 text-xs'
                onClick={() => setStatusMode('stuck')}
              >
                {t('Stuck')}
              </Button>
              <Button
                variant={statusMode === 'all' ? 'secondary' : 'ghost'}
                size='sm'
                className='h-7 px-2 text-xs'
                onClick={() => setStatusMode('all')}
              >
                {t('All')}
              </Button>
            </div>
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    variant='ghost'
                    size='sm'
                    className='text-muted-foreground gap-1.5'
                    onClick={() => setSettingsOpen(true)}
                  >
                    <Settings2 className='size-4' />
                    {t('Queue settings')}
                  </Button>
                }
              />
              <TooltipContent>{t('Queue settings')}</TooltipContent>
            </Tooltip>
          </div>
        </CardHeader>
        <CardContent className='flex min-h-0 flex-1 flex-col overflow-hidden'>
          {/* 维度标签行：全部 | 模型 | 密钥名称 | 渠道。 */}
          <div
            role='group'
            aria-label={t('Filter dimension')}
            className='mb-1.5 flex flex-wrap items-center gap-1.5'
          >
            {[
              { k: 'all' as FeedDim, label: t('All') },
              { k: 'model' as FeedDim, label: t('Model') },
              { k: 'token' as FeedDim, label: t('Token Name') },
              { k: 'channel' as FeedDim, label: t('Channel') },
            ].map((tagDef) => (
              <button
                key={tagDef.k}
                type='button'
                onClick={() => {
                  setDim(tagDef.k)
                  setDimValue('')
                }}
                className={cn(
                  'rounded-md border px-2 py-0.5 text-xs transition-colors',
                  dim === tagDef.k
                    ? 'border-primary/40 bg-primary/10 text-foreground'
                    : 'border-border/60 bg-muted/30 text-muted-foreground hover:text-foreground'
                )}
              >
                {tagDef.label}
              </button>
            ))}
          </div>
          {/* 值标签行：选中维度后展示该维度的去重值（点选过滤，再点取消）。 */}
          {dim !== 'all' && valueTags.length > 0 && (
            <div
              role='group'
              aria-label={t('Filter values')}
              className='mb-1.5 flex flex-wrap items-center gap-1.5'
            >
              <button
                type='button'
                onClick={() => setDimValue('')}
                className={cn(
                  'rounded-md border px-2 py-0.5 text-xs transition-colors',
                  dimValue === ''
                    ? 'border-primary/40 bg-primary/10 text-foreground'
                    : 'border-border/60 bg-muted/30 text-muted-foreground hover:text-foreground'
                )}
              >
                {t('All')}
              </button>
              {valueTags.map((tag) => (
                <button
                  key={tag.v}
                  type='button'
                  onClick={() =>
                    setDimValue((current) => (current === tag.v ? '' : tag.v))
                  }
                  className={cn(
                    'rounded-md border px-2 py-0.5 text-xs transition-colors',
                    dimValue === tag.v
                      ? 'border-primary/40 bg-primary/10 text-foreground'
                      : 'border-border/60 bg-muted/30 text-muted-foreground hover:text-foreground'
                  )}
                >
                  {tag.v}
                  <span className='text-muted-foreground ml-1'>{tag.c}</span>
                </button>
              ))}
            </div>
          )}
          <FeedViewBody
            view={view}
            rows={rows}
            barData={barData}
            lineData={lineData}
            now={now}
            emptyMessage={emptyMessage}
          />
        </CardContent>
      </Card>
      <Sheet open={settingsOpen} onOpenChange={setSettingsOpen}>
        <SheetContent className='sm:max-w-xl'>
          <SheetHeader>
            <SheetTitle>{t('Queue settings')}</SheetTitle>
          </SheetHeader>
          <QueueSettingsCard />
        </SheetContent>
      </Sheet>
    </>
  )
}

/** 列表 / 图表 / 图线 视图主体：行数据已经过筛选与排序。 */
function FeedViewBody(props: {
  view: FeedView
  rows: QueueFeedEntry[]
  barData: { name: string; value: number }[]
  lineData: { t: number; dur: number }[]
  now: number
  emptyMessage: string
}) {
  const { t } = useTranslation()
  if (props.view === 'list') {
    return (
      <QueueFeedList
        entries={props.rows}
        now={props.now}
        emptyMessage={props.emptyMessage}
      />
    )
  }
  if (props.view === 'bars') {
    if (props.rows.length === 0) {
      return <ChartPlaceholder message={props.emptyMessage} />
    }
    return (
      <>
        {props.rows.length > FEED_BAR_CAP && (
          <p className='text-muted-foreground mb-1 text-xs'>
            {t('Top {{n}} shown.', { n: FEED_BAR_CAP })}
          </p>
        )}
        <ChartContainer
          config={{ value: { label: t('Duration'), color: 'var(--chart-1)' } }}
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
              width={130}
              tickLine={false}
              axisLine={false}
              tickFormatter={(v: string) =>
                v.length > 16 ? `${v.slice(0, 15)}…` : v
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
      </>
    )
  }
  // 图线视图：一条请求构不成线，给收集中占位（不闪跳，保持图表盒子）。
  if (props.lineData.length < 2) {
    return (
      <ChartPlaceholder
        message={
          props.rows.length === 0
            ? props.emptyMessage
            : t('Collecting samples…')
        }
      />
    )
  }
  return (
    <ChartContainer
      config={{ dur: { label: t('Duration'), color: 'var(--chart-1)' } }}
      className='aspect-auto h-full min-h-[160px] w-full'
    >
      <LineChart
        data={props.lineData}
        margin={{ top: 8, right: 8, left: -14, bottom: 0 }}
      >
        <CartesianGrid vertical={false} strokeDasharray='3 3' />
        <XAxis
          dataKey='t'
          tickLine={false}
          axisLine={false}
          minTickGap={48}
          tickFormatter={(v: number) => dayjs(v).format('HH:mm:ss')}
        />
        <YAxis
          allowDecimals={false}
          tickLine={false}
          axisLine={false}
          width={36}
        />
        <ChartTooltip content={<ChartTooltipContent />} />
        <Line
          dataKey='dur'
          type='stepAfter'
          stroke='var(--color-dur)'
          strokeWidth={2}
          dot={{ r: 2 }}
          isAnimationActive={false}
        />
      </LineChart>
    </ChartContainer>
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

/** Presentational feed rows; `now` is injected by the single card ticker. */
export function QueueFeedList(props: {
  entries: QueueFeedEntry[]
  now: number
  emptyMessage?: string
}) {
  const { t } = useTranslation()
  const rows = props.entries
  const emptyMessage =
    props.emptyMessage ?? t('No requests have passed the concurrency gate yet.')

  // The scroll container renders in BOTH branches so the card's height
  // contract (body scrolls, page never) holds when the feed is empty too.
  return (
    <div className='flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto'>
      {rows.length === 0 ? (
        <p className='text-muted-foreground py-8 text-center text-xs'>
          {emptyMessage}
        </p>
      ) : null}
      {rows.map((entry) => {
        const status = statusOf(entry)
        const statusLabels: Record<FeedStatus, string> = {
          queued: t('Queued'),
          processing: t('Processing'),
          finished: t('Finished'),
          rejected: t('Rejected'),
        }
        const label = statusLabels[status]
        // Ended-at cell: the clock when finished, an em dash for rows still
        // running (their live duration is carried by the status badge).
        let endedCell: ReactNode = '—'
        if (entry.endedAt > 0) {
          endedCell = (
            <>
              {formatClock(entry.endedAt)}
              {entry.startedAt > 0 && (
                <span className='text-foreground/80 ml-1'>
                  ({formatDuration(entry.startedAt, entry.endedAt)})
                </span>
              )}
            </>
          )
        }
        return (
          <div
            key={entry.id}
            className='border-border/60 bg-muted/20 flex flex-wrap items-center gap-x-3 gap-y-1 rounded-md border px-2 py-1.5 text-xs'
          >
            <Badge
              variant='outline'
              className={cn('gap-1 px-1.5', STATUS_CHIP[status])}
            >
              {label}
            </Badge>
            {/* 密钥名称为主体；scope/模型降级为 hover title（信息去噪）。 */}
            <span
              title={`${entry.scope} · ${entry.model}`}
              className='text-foreground max-w-44 truncate font-medium'
            >
              {entry.tokenName || `Key #${entry.tokenId}`}
            </span>
            {entry.model !== '*' && entry.model !== '' && (
              <span className='text-muted-foreground/80 font-mono text-[11px]'>
                {entry.model}
              </span>
            )}
            {/* 渠道在准入时刻尚未确定：结束时盖章，未派发显示 —。 */}
            <span className='text-muted-foreground/80 flex items-center gap-1'>
              {t('Channel')}:{' '}
              {entry.channelName ||
                (entry.channelId > 0 ? `#${entry.channelId}` : '—')}
            </span>
            <span className='text-muted-foreground ml-auto flex flex-wrap items-center gap-x-3 gap-y-0.5 tabular-nums'>
              <span title={t('Enqueued')}>
                {t('Enqueued')} {formatClock(entry.enqueuedAt)}
              </span>
              <span title={t('Started at')}>
                {t('Started at')}{' '}
                {entry.startedAt > 0 ? (
                  <>
                    {formatClock(entry.startedAt)}
                    {/* 运行中的行把已处理时长实时挂在开始时刻之后。 */}
                    {entry.endedAt === 0 && (
                      <span className='text-foreground ml-1 font-semibold'>
                        {formatElapsed(entry.startedAt, props.now)}
                      </span>
                    )}
                  </>
                ) : (
                  <span className='text-warning font-semibold'>
                    {formatElapsed(entry.enqueuedAt, props.now)}
                  </span>
                )}
              </span>
              <span title={t('Ended at')}>
                {t('Ended at')} {endedCell}
              </span>
            </span>
            {entry.outcome !== '' && entry.outcome !== 'done' && (
              <span className='text-muted-foreground/70 font-mono text-[10px]'>
                {entry.outcome}
              </span>
            )}
          </div>
        )
      })}
    </div>
  )
}
