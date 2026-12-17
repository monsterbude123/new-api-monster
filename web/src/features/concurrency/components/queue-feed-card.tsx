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
import { Settings2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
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

import type { QueueFeedEntry } from '../lib/concurrency-transform'
import { QueueSettingsCard } from './queue-settings-card'

// ONE wall-clock ticker for the whole card: every running row derives its
// live elapsed from this single 1s tick. One interval per card (never per
// row), cleared on unmount — the resource contract for this card.
const TICK_MS = 1000

function formatClock(ms: number): string {
  return dayjs(ms).format('HH:mm:ss')
}

function formatElapsed(ms: number, now: number): string {
  const s = Math.max(0, Math.round((now - ms) / 1000))
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m${s % 60}s`
}

function formatDuration(startedAt: number, endedAt: number): string {
  const s = Math.round((endedAt - startedAt) / 1000)
  return s < 1 ? '<1s' : `${s}s`
}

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

/**
 * The admin queue ticker: every request that passes the concurrency gate is
 * broadcast in queue order (newest first; the backend keeps a rolling window
 * of 50) with its three timestamps — 入队 → 开始处理 → 响应结束. Rows still
 * queued / processing compute their elapsed LIVE. The bounded wait-queue
 * settings moved into the gear-triggered drawer so this feed owns the card
 * body.
 *
 * Resource contract: exactly ONE 1s interval drives every live elapsed in
 * the card (never per-row timers), and it is cleared on unmount — no
 * instances can pile up and nothing leaks.
 */
export function QueueFeedCard(props: { entries?: QueueFeedEntry[] }) {
  const { t } = useTranslation()
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [now, setNow] = useState(() => Date.now())
  const entries = props.entries ?? []

  useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), TICK_MS)
    return () => window.clearInterval(id)
  }, [])

  const runningCount = entries.filter((entry) => entry.endedAt === 0).length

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
                runningCount > 0
                  ? 'text-foreground border-primary/40 bg-primary/10'
                  : 'text-muted-foreground'
              )}
            >
              {t('Queued')}+{t('Processing')}: {runningCount}
            </Badge>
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
        </CardHeader>
        <CardContent className='flex min-h-0 flex-1 flex-col overflow-hidden'>
          <QueueFeedList entries={entries} now={now} />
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

/** Presentational feed rows; `now` is injected by the single card ticker. */
export function QueueFeedList(props: {
  entries: QueueFeedEntry[]
  now: number
}) {
  const { t } = useTranslation()
  const rows = [...props.entries].reverse() // newest first for the ticker

  // The scroll container renders in BOTH branches so the card's height
  // contract (body scrolls, page never) holds when the feed is empty too.
  return (
    <div className='flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto'>
      {rows.length === 0 ? (
        <p className='text-muted-foreground py-8 text-center text-xs'>
          {t('No requests have passed the concurrency gate yet.')}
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
        // Ended-at cell: the clock when finished, the LIVE relay time while
        // processing, an em dash for queued rows.
        let endedCell: React.ReactNode = '—'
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
        } else if (status === 'processing') {
          endedCell = (
            <span className='text-primary font-semibold'>
              {formatElapsed(entry.startedAt, props.now)}
            </span>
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
            <span className='text-muted-foreground font-mono text-[11px]'>
              {entry.scope}
            </span>
            {entry.model !== '*' && entry.model !== '' && (
              <span className='text-muted-foreground/80 font-mono text-[11px]'>
                {entry.model}
              </span>
            )}
            <span className='text-muted-foreground ml-auto flex flex-wrap items-center gap-x-3 gap-y-0.5 tabular-nums'>
              <span title={t('Enqueued')}>
                {t('Enqueued')} {formatClock(entry.enqueuedAt)}
              </span>
              <span title={t('Started at')}>
                {t('Started at')}{' '}
                {entry.startedAt > 0 ? (
                  formatClock(entry.startedAt)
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
