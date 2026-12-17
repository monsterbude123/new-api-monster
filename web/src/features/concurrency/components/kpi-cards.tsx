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
import { Activity, Gauge, Hourglass, Layers, ShieldAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Card, CardContent } from '@/components/ui/card'
import { Progress } from '@/components/ui/progress'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

import {
  deriveAvgQueueWait,
  deriveKpi,
  deriveWindowKpi,
  type ConcurrencyScopeSnapshot,
  type ConcurrencyTrendPoint,
  type QueueFeedEntry,
} from '../lib/concurrency-transform'

interface KpiCardsProps {
  scopes: ConcurrencyScopeSnapshot[]
  loading?: boolean
  error?: boolean
  /**
   * Requests currently waiting in the bounded queue (live snapshot envelope
   * total); only read by the live tiles — window mode derives its own
   * peak-queued from the history points.
   */
  queued?: number
  /**
   * Live queue-feed ring: the source for the avg-queue-wait tile (the
   * panel's own domain metric — global efficiency lives on the dashboard).
   */
  queueFeed?: QueueFeedEntry[]
  /**
   * Non-null selects the historical-window tile set derived from these
   * points (peak / mean / rejected / active share); null keeps the live
   * tiles. Without this split the row keeps ticking on live snapshot values
   * underneath a static historical chart — two clocks on one card.
   */
  windowPoints?: ConcurrencyTrendPoint[] | null
  /** Drives the skeleton while the history query is fetching. */
  windowLoading?: boolean
}

/**
 * One hover-metric cell of the combined gauge: the label/value pair stays
 * compact on the row and its long explanation lives in the tooltip, so the
 * four KPI descriptions stop consuming a permanent display line each.
 */
function GaugeMetric(props: {
  icon?: React.ReactNode
  label: string
  value: string | number
  description: string
  tone?: string
  loading?: boolean
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            className={cn(
              'hover:bg-muted/40 inline-flex cursor-help items-center gap-1.5 rounded-md px-1.5 py-0.5',
              props.tone
            )}
          >
            {props.icon}
            <span className='text-muted-foreground text-xs whitespace-nowrap'>
              {props.label}
            </span>
            <span className='text-foreground text-sm font-semibold tabular-nums'>
              {props.loading ? '…' : props.value}
            </span>
          </span>
        }
      >
        <TooltipContent className='max-w-72'>
          <p className='text-foreground text-xs font-medium'>{props.label}</p>
          <p className='text-muted-foreground text-xs'>{props.description}</p>
        </TooltipContent>
      </TooltipTrigger>
    </Tooltip>
  )
}

/**
 * Renders the KPI strip the admin sees above the trend chart (contract
 * Y-3). Live mode collapses the four tiles into ONE combined gauge — a
 * utilisation bar plus compact hover-metric cells — so the row reads at a
 * glance and the long explanations move into hover tooltips. Window mode
 * keeps the four aggregate tiles (peak / mean / rejected / active share).
 * Pure presentation.
 */
export function KpiCards({
  scopes,
  loading,
  error,
  queued,
  queueFeed,
  windowPoints,
  windowLoading,
}: KpiCardsProps) {
  const { t } = useTranslation()

  if (windowPoints) {
    const wk = deriveWindowKpi(windowPoints)
    // Same compact strip as live mode: the four window aggregates share one
    // card row and their explanations live in the hover tooltips.
    return (
      <Card className='shrink-0'>
        <CardContent className='flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-3'>
          <GaugeMetric
            icon={<Activity className='text-accent-1 size-4' />}
            label={t('Peak in-flight')}
            value={wk.peak}
            description={t(
              'Highest in-flight requests in the selected window.'
            )}
            loading={windowLoading}
          />
          <GaugeMetric
            icon={<Layers className='text-accent-2 size-4' />}
            label={t('Average in-flight')}
            value={wk.avg.toFixed(1)}
            description={t(
              'Average in-flight requests across the selected window.'
            )}
            loading={windowLoading}
          />
          <GaugeMetric
            icon={<ShieldAlert className='text-destructive size-4' />}
            label={t('Rejected in window')}
            value={wk.rejected}
            description={t(
              'Concurrency 429 responses observed in the trend window.'
            )}
            tone={
              wk.rejected > 0
                ? 'bg-destructive/10 text-destructive rounded-md'
                : undefined
            }
            loading={windowLoading}
          />
          <GaugeMetric
            icon={<Gauge className='text-accent-3 size-4' />}
            label={t('Active share')}
            value={`${Math.round(wk.activeShare * 100)}%`}
            description={t(
              'Share of sampled time with at least one request in flight.'
            )}
            loading={windowLoading}
          />
          <GaugeMetric
            icon={<Hourglass className='text-accent-2 size-4' />}
            label={t('Peak queued')}
            value={wk.peakQueued}
            description={t('Peak queue depth observed in the selected window.')}
            tone={
              wk.peakQueued > 0
                ? 'bg-warning/10 text-foreground rounded-md'
                : undefined
            }
            loading={windowLoading}
          />
        </CardContent>
      </Card>
    )
  }

  const kpi = deriveKpi(scopes)
  const utilisationPct = Math.round(kpi.avgUtilization * 100)
  // 面板独有域指标：排队等待（用户感知首包 = 这里 + 概览的 TTFT）；
  // 环里没有已完成样本时不渲染，避免伪造 0s。
  const avgQueueWait = deriveAvgQueueWait(queueFeed)

  return (
    <Card className='shrink-0'>
      <CardContent className='flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-3'>
        <GaugeMetric
          icon={<Activity className='text-accent-1 size-4' />}
          label={t('Total in-flight requests')}
          value={kpi.totalCurrent}
          description={t(
            'Unique in-flight requests across every active user bucket.'
          )}
          loading={loading}
        />
        <GaugeMetric
          icon={<Layers className='text-accent-2 size-4' />}
          label={t('Configured concurrency caps')}
          value={kpi.totalLimit}
          description={t(
            'Sum of explicit per-key / per-user caps (unlimited scopes excluded).'
          )}
          loading={loading}
        />
        {/* The gauge itself: capped-bucket mean utilisation, its tooltip
            carrying the metric definition. */}
        <Tooltip>
          <TooltipTrigger
            render={
              <span className='hover:bg-muted/40 inline-flex min-w-52 flex-1 cursor-help items-center gap-2 rounded-md px-1.5 py-0.5'>
                <Progress
                  value={utilisationPct}
                  aria-label={`${utilisationPct}%`}
                  className='h-2 min-w-28 flex-1'
                />
                <span className='text-foreground text-sm font-semibold tabular-nums'>
                  {loading ? '…' : `${utilisationPct}%`}
                </span>
              </span>
            }
          >
            <TooltipContent className='max-w-72'>
              <p className='text-foreground text-xs font-medium'>
                {t('Average utilisation')}
              </p>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Mean of capped-bucket utilisation. 0% means no caps are currently in use.'
                )}
              </p>
            </TooltipContent>
          </TooltipTrigger>
        </Tooltip>
        <GaugeMetric
          icon={<Hourglass className='text-accent-3 size-4' />}
          label={t('Queued')}
          value={queued ?? 0}
          description={t('Requests currently waiting in the bounded queue.')}
          tone={
            (queued ?? 0) > 0
              ? 'bg-warning/10 text-foreground rounded-md'
              : undefined
          }
          loading={loading}
        />
        <GaugeMetric
          icon={<ShieldAlert className='text-destructive size-4' />}
          label={t('Over-limit scopes')}
          value={kpi.overLimitScopes}
          description={t(
            'Number of per-key / per-user buckets currently exceeding their configured cap.'
          )}
          tone={
            kpi.overLimitScopes > 0
              ? 'bg-destructive/10 text-destructive rounded-md'
              : undefined
          }
          loading={loading}
        />
        {/* 面板独有域指标：排队等待（用户感知首包 = 这里 + 概览的 TTFT）。 */}
        {avgQueueWait !== null && (
          <GaugeMetric
            icon={<Hourglass className='text-accent-1 size-4' />}
            label={t('Avg queue wait')}
            value={`${avgQueueWait.toFixed(1)}s`}
            description={t(
              'Mean time a finished request spent waiting in the bounded queue (recent feed).'
            )}
            tone={
              avgQueueWait > 1
                ? 'bg-warning/10 text-foreground rounded-md'
                : undefined
            }
          />
        )}
        {error ? (
          <span className='text-destructive text-xs'>
            {t('Failed to load')}
          </span>
        ) : null}
      </CardContent>
    </Card>
  )
}
