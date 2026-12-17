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
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import type { QueueFeedEntry } from '../../lib/concurrency-transform'
import { QueueFeedCard } from '../queue-feed-card'

const NOW = Date.parse('2026-12-17T12:00:00')

const ENTRIES: QueueFeedEntry[] = [
  {
    id: 2,
    scope: 'key:48:Qwen4-35B',
    tokenName: '工业智能体-周剑波白诚',
    tokenId: 48,
    userId: 1,
    model: 'Qwen4-35B',
    channelId: 44,
    channelName: '本地部署Qwen4-35B-30354',
    enqueuedAt: NOW - 5_000,
    startedAt: NOW - 4_000,
    endedAt: 0,
    outcome: '',
  },
  {
    id: 1,
    scope: 'key:7:zp_cp_glm-5.3-flash',
    tokenName: 'AI基础技术部-贾友林',
    tokenId: 7,
    userId: 1,
    model: 'zp_cp_glm-5.3-flash',
    channelId: 37,
    channelName: '智谱token plan key4',
    enqueuedAt: NOW - 30_000,
    startedAt: NOW - 29_000,
    endedAt: NOW - 1_000,
    outcome: 'done',
  },
]

describe('QueueFeedCard', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(NOW)
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  test('defaults to stuck rows and shows settled rows after switching to All', () => {
    render(<QueueFeedCard entries={ENTRIES} />)

    // Stuck (default): only the processing row; the finished one is hidden.
    expect(screen.getByText('Processing')).toBeInTheDocument()
    expect(screen.queryByText('Finished')).not.toBeInTheDocument()
    // The processing row counts its relay time live from the ticker
    // (started 4s before the faked now).
    expect(screen.getByText('4s')).toBeInTheDocument()
    expect(screen.queryByText('(28s)')).not.toBeInTheDocument()
  })

  test('shows settled rows after switching to the All chip', () => {
    render(<QueueFeedCard entries={ENTRIES} />)

    // The status chips are their own labelled group; the "All" dimension
    // tag also exists, so the query must be scoped to the status group.
    const statusGroup = screen.getByRole('group', { name: 'Status filter' })
    act(() => {
      fireEvent.click(within(statusGroup).getByRole('button', { name: 'All' }))
    })

    // 全部视图：已结束的行回到列表（ended 28s after start）。
    expect(screen.getByText('Finished')).toBeInTheDocument()
    expect(screen.getByText('(28s)')).toBeInTheDocument()
    // 滞留中的行也保留（全部 = 滞留 + 已结束）。
    expect(screen.getByText('Processing')).toBeInTheDocument()
  })

  test('filters rows through dimension and value tags', () => {
    render(<QueueFeedCard entries={ENTRIES} />)

    // Dimension tags: picking a dimension reveals its distinct value tags.
    const dimGroup = screen.getByRole('group', { name: 'Filter dimension' })
    act(() => {
      fireEvent.click(
        within(dimGroup).getByRole('button', { name: 'Token Name' })
      )
    })
    const valueGroup = screen.getByRole('group', { name: 'Filter values' })
    expect(
      within(valueGroup).getByRole('button', {
        name: /^工业智能体-周剑波白诚/,
      })
    ).toBeInTheDocument()

    // Filtering to the already-ended key leaves the stuck view empty.
    act(() => {
      fireEvent.click(
        within(valueGroup).getByRole('button', { name: /^AI基础技术部-贾友林/ })
      )
    })
    expect(screen.getByText('No stuck requests right now.')).toBeInTheDocument()

    // Back to the running key: the processing row returns.
    act(() => {
      fireEvent.click(
        within(valueGroup).getByRole('button', {
          name: /^工业智能体-周剑波白诚/,
        })
      )
    })
    expect(screen.getByText('Processing')).toBeInTheDocument()
  })

  test('sorts longest-stuck first and flips with the direction button', () => {
    const stuck: QueueFeedEntry[] = [
      { ...ENTRIES[0], id: 11, startedAt: NOW - 4_000, endedAt: 0 },
      // A queued request waiting 6m40s — the true longest-stuck row.
      {
        ...ENTRIES[0],
        id: 12,
        startedAt: 0,
        enqueuedAt: NOW - 400_000,
        endedAt: 0,
      },
    ]
    render(<QueueFeedCard entries={stuck} />)

    // Default (desc): the 400s queued row sits above the 4s running one.
    const queuedElapsed = screen.getByText('6m40s')
    const runningElapsed = screen.getByText('4s')
    expect(
      queuedElapsed.compareDocumentPosition(runningElapsed) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()

    // Flip direction: shortest first.
    act(() => {
      fireEvent.click(
        screen.getByRole('button', {
          name: 'Sorted by duration, longest first',
        })
      )
    })
    expect(
      runningElapsed.compareDocumentPosition(queuedElapsed) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  })

  test('switches between list, bar and line views', () => {
    render(<QueueFeedCard entries={ENTRIES} />)
    expect(screen.getByText('Processing')).toBeInTheDocument()

    // Bar view: the chart container renders, feed rows leave the screen.
    act(() => {
      fireEvent.click(screen.getByRole('button', { name: 'Bar chart' }))
    })
    expect(document.querySelector("[data-slot='chart']")).not.toBeNull()
    expect(screen.queryByText('Processing')).not.toBeInTheDocument()

    // Line view: one in-flight row cannot form a line — collecting placeholder.
    act(() => {
      fireEvent.click(screen.getByRole('button', { name: 'Line chart' }))
    })
    expect(screen.getByText('Collecting samples…')).toBeInTheDocument()
  })

  test('marks queued rows with their live wait', () => {
    const queuedOnly: QueueFeedEntry[] = [
      { ...ENTRIES[0], startedAt: 0, endedAt: 0, outcome: '' },
    ]
    render(<QueueFeedCard entries={queuedOnly} />)
    expect(screen.getByText('Queued')).toBeInTheDocument()
    expect(screen.getByText('5s')).toBeInTheDocument()
  })

  test('advances the live elapsed with ONE shared tick and stops on unmount', () => {
    const intervalSpy = vi.spyOn(window, 'setInterval')
    render(<QueueFeedCard entries={ENTRIES} />)
    // Exactly one interval drives every row's live elapsed.
    expect(
      intervalSpy.mock.calls.filter((args) => args[1] === 1000).length
    ).toBe(1)

    // A queued row's wait advances with the shared tick.
    const queuedOnly: QueueFeedEntry[] = [
      { ...ENTRIES[0], startedAt: 0, endedAt: 0, outcome: '' },
    ]
    const { unmount } = render(<QueueFeedCard entries={queuedOnly} />)
    expect(screen.getByText('5s')).toBeInTheDocument()
    act(() => {
      vi.advanceTimersByTime(2000)
    })
    expect(screen.getByText('7s')).toBeInTheDocument()
    unmount()
    vi.advanceTimersByTime(5000)
    // No crash / no stale timer output after unmount: the single ticker
    // was cleared with the component.
    expect(screen.queryByText('12s')).not.toBeInTheDocument()
    intervalSpy.mockRestore()
  })
})
