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

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import dayjs from '@/lib/dayjs'

import type { ConcurrencyTrendPoint } from '../lib/concurrency-transform'
import { TrendChart } from './trend-chart'

interface TrendCardProps {
  isLive: boolean
  /** Live queue depth; undefined (older backend) hides the chip. */
  queued?: number
  rejectedInWindow: number
  points: ConcurrencyTrendPoint[]
  emptyMessage?: string
}

/**
 * Card wrapping the in-flight trend with the live queue-depth chip and the
 * window's rejection delta. 图线/列表 toggle: the trend renders as the area
 * chart or as a plain point list — same data, two readings. Pure
 * presentation; window state comes from the page (useConcurrencyWindow).
 */
export function TrendCard(props: TrendCardProps) {
  const { t } = useTranslation()
  const [view, setView] = useState<'chart' | 'list'>('chart')
  return (
    <Card className='h-full min-h-0'>
      <CardHeader className='flex flex-row flex-wrap items-center justify-between gap-2 space-y-0'>
        <CardTitle>{t('In-flight trend')}</CardTitle>
        <div className='flex flex-wrap items-center gap-4 text-sm tabular-nums'>
          {/* Queue depth is live snapshot state, so it only exists in
              the live window — historical windows chart recorded
              counters. */}
          {props.isLive && props.queued !== undefined && (
            <span>
              {t('Queued')}: {props.queued}
            </span>
          )}
          <span>
            {t('Rejected in window')}: {props.rejectedInWindow}
          </span>
          <div className='border-border/60 flex items-center overflow-hidden rounded-md border'>
            <Button
              variant={view === 'chart' ? 'secondary' : 'ghost'}
              size='sm'
              className='h-7 px-2 text-xs'
              onClick={() => setView('chart')}
            >
              {t('Chart')}
            </Button>
            <Button
              variant={view === 'list' ? 'secondary' : 'ghost'}
              size='sm'
              className='h-7 px-2 text-xs'
              onClick={() => setView('list')}
            >
              {t('List')}
            </Button>
          </div>
        </div>
      </CardHeader>
      <CardContent className='flex min-h-0 flex-1 flex-col overflow-hidden'>
        {view === 'chart' ? (
          <TrendChart points={props.points} emptyMessage={props.emptyMessage} />
        ) : (
          <div className='min-h-0 flex-1 overflow-y-auto'>
            <Table>
              <TableHeader className='[&_th]:bg-background [&_th]:sticky [&_th]:top-0'>
                <TableRow>
                  <TableHead>{t('Time')}</TableHead>
                  <TableHead className='text-right'>{t('In-flight')}</TableHead>
                  {props.points.some((p) => p.queued !== undefined) && (
                    <TableHead className='text-right'>{t('Queued')}</TableHead>
                  )}
                  <TableHead className='text-right'>
                    {t('Rejected in window')}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {props.points.length === 0 ? (
                  <TableRow>
                    <TableCell
                      colSpan={
                        props.points.some((p) => p.queued !== undefined) ? 4 : 3
                      }
                      className='text-muted-foreground py-8 text-center'
                    >
                      {props.emptyMessage ?? t('No samples in this window.')}
                    </TableCell>
                  </TableRow>
                ) : (
                  [...props.points].reverse().map((point) => (
                    <TableRow key={point.t}>
                      <TableCell className='text-muted-foreground tabular-nums'>
                        {dayjs(point.t).format('HH:mm:ss')}
                      </TableCell>
                      <TableCell className='text-right tabular-nums'>
                        {point.inFlight}
                      </TableCell>
                      {point.queued !== undefined && (
                        <TableCell className='text-right tabular-nums'>
                          {point.queued}
                        </TableCell>
                      )}
                      <TableCell className='text-right tabular-nums'>
                        {point.rejections}
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>
        )}
      </CardContent>
    </Card>
  )
}
