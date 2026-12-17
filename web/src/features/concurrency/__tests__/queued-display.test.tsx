/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { ConcurrencyAdminPage } from '../index'

// The chart pulls in a full visualization stack; the queued chip's contract
// lives in the card header, so the chart itself is not under test here.
vi.mock('../components/trend-chart', () => ({
  TrendChart: () => <div data-testid='trend-chart' />,
}))

vi.mock('../hooks/use-concurrency-history', () => ({
  useConcurrencyHistory: () => ({
    data: undefined,
    isLoading: false,
    isError: false,
  }),
}))

vi.mock('../hooks/use-concurrency-snapshot', () => {
  const snapshot = {
    scopes: [
      {
        scope: 'key:26:*',
        kind: 'key',
        subjectId: 26,
        model: '*',
        current: 1,
        limit: 5,
        utilization: 0.2,
        lastUpdatedAt: 1,
        queued: 3,
      },
    ],
    generatedAt: 1_767_225_845_000,
    rejections: 0,
    queued: 7,
    degraded: { active: false, lastDegradedAt: 0, consecutiveFailures: 0 },
  }
  return {
    useConcurrencySnapshot: () => ({
      data: snapshot,
      isLoading: false,
      isError: false,
    }),
  }
})

function renderPage() {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, message: '', data: [] },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <ConcurrencyAdminPage />
    </QueryClientProvider>
  )
}

describe('concurrency page queued counter', () => {
  test('shows the queued count beside the rejection delta in live mode', async () => {
    renderPage()

    expect(await screen.findByText(/^Queued: 7$/)).toBeInTheDocument()
    expect(screen.getByText(/^Rejected in window: 0$/)).toBeInTheDocument()
    // The queue feed card replaced the always-visible settings card.
    expect(await screen.findByText('Request queue feed')).toBeInTheDocument()
  })

  test('surfaces per-scope queue depth in the bucket table', async () => {
    renderPage()

    // The bucket table carries its own queued column: the key row shows the
    // waiters whose queued batch tracks it (3 of the envelope's 7 — per-row
    // numbers are scope coverage, not the request total).
    expect(
      screen.getByRole('columnheader', { name: 'Queued' })
    ).toBeInTheDocument()
    const row = (await screen.findByText('key:26:*')).closest('tr')
    expect(row).not.toBeNull()
    expect(row).toHaveTextContent('3')
  })

  test('hides the queued count when a historical window is selected', async () => {
    renderPage()
    const user = userEvent.setup()

    await screen.findByText(/^Queued: 7$/)
    await user.click(screen.getAllByRole('combobox')[0])
    await user.click(await screen.findByRole('option', { name: 'Last hour' }))

    expect(screen.queryByText(/^Queued:/)).not.toBeInTheDocument()
    expect(screen.getByText(/^Rejected in window:/)).toBeInTheDocument()
  })
})

describe('one-screen layout contract (spec §1/§2)', () => {
  test('page root is height-constrained so the page itself never scrolls', () => {
    const { container } = renderPage()

    const root = container.firstElementChild
    expect(root).not.toBeNull()
    // h-full borrows the shell's fixed viewport height; min-h-0 lets the
    // flex column shrink instead of overflowing it.
    expect(root).toHaveClass('h-full', 'min-h-0', 'flex', 'flex-col')
    expect(root).not.toHaveClass('overflow-y-auto', 'overflow-auto')
  })

  test('the elastic region is the only scrolling area and locks to a 2x2 grid at lg', () => {
    const { container } = renderPage()

    const root = container.firstElementChild as HTMLElement
    const region = [...root.children].find((el) =>
      el.classList.contains('flex-1')
    )
    expect(region).toBeDefined()
    // Below lg the region scrolls internally; at lg+ it stops scrolling and
    // hands overflow to the individual card bodies.
    expect(region).toHaveClass('min-h-0', 'overflow-y-auto')
    expect(region).toHaveClass('lg:overflow-hidden')
    const grid = region?.querySelector('.lg\\:grid-cols-2')
    expect(grid).not.toBeNull()
    expect(grid).toHaveClass('lg:grid-rows-2')
  })

  test('card bodies scroll inside their cell instead of the page', () => {
    renderPage()

    // The queue feed card body is the scroll area (the KPI gauge card that
    // precedes it is a fixed one-line strip, not a scroller).
    const feedCard = [...document.querySelectorAll('[data-slot=card]')].find(
      (el) => el.textContent?.includes('Request queue feed')
    )
    expect(feedCard).not.toBeUndefined()
    const body = feedCard?.querySelector('[data-slot=card-content]')
    expect(body).not.toBeNull()
    expect(body).toHaveClass('min-h-0', 'flex-1', 'flex-col', 'overflow-hidden')
    // The feed list itself is the scroller inside that body.
    const list = feedCard?.querySelector('.overflow-y-auto')
    expect(list).not.toBeNull()
  })

  test('the queue settings live in the gear-triggered drawer', async () => {
    const user = userEvent.setup()
    renderPage()

    // Closed by default: the settings card is not on the page.
    expect(screen.queryByText('Bounded wait queue')).not.toBeInTheDocument()

    await user.click(
      await screen.findByRole('button', { name: 'Queue settings' })
    )
    // The drawer carries the original settings card (title + enable switch).
    expect(await screen.findByText('Bounded wait queue')).toBeInTheDocument()
    expect(
      screen.getByRole('switch', { name: 'Enable queueing' })
    ).toBeInTheDocument()
  })
})
