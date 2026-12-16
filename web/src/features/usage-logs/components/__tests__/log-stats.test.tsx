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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import i18next from 'i18next'
import { expect, it, vi } from 'vitest'

import type { LogStatistics } from '../../types'
import { UsageLogsProvider } from '../usage-logs-provider'
import { CommonLogsStats } from '../common-logs-stats'

// The statistics bar renders the rate over the selected range and the cache
// hit rate of that range. The router and the API are the boundaries here:
// the bar only reacts to the numbers the backend reports.
vi.mock('@tanstack/react-router', () => ({
  getRouteApi: () => ({ useSearch: () => ({}) }),
}))

const stats: LogStatistics = {
  quota: 545764,
  rpm: 1234.5,
  tpm: 98765.25,
  cache_hit_rate: 33.333,
}

vi.mock('../../api', () => ({
  getLogStats: () =>
    Promise.resolve({ success: true, data: stats } as never),
  getUserLogStats: () =>
    Promise.resolve({ success: true, data: stats } as never),
}))

function renderStats() {
  return render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <UsageLogsProvider>
        <CommonLogsStats />
      </UsageLogsProvider>
    </QueryClientProvider>
  )
}

it('shows the range rate and the cache hit rate instead of a zero', async () => {
  renderStats()
  expect(await screen.findByText('Avg Cache Hit Rate')).toBeVisible()
  expect(screen.getByText('1,234.5')).toBeVisible()
  expect(screen.getByText('98,765.25')).toBeVisible()
  expect(screen.getByText('33.33%')).toBeVisible()
})

it('reports a missing cache hit rate as a dash', async () => {
  stats.cache_hit_rate = null
  renderStats()
  expect(await screen.findByText('Avg Cache Hit Rate')).toBeVisible()
  expect(screen.getByText('-')).toBeVisible()
  stats.cache_hit_rate = 33.333
})

it('renders the numbers in the interface language after a language switch', async () => {
  renderStats()
  expect(await screen.findByText('1,234.5')).toBeVisible()

  await i18next.changeLanguage('fr')
  expect(await screen.findByText(/1\s234,5/)).toBeVisible()
  expect(screen.getByText(/33,33\s?%/)).toBeVisible()

  await i18next.changeLanguage('en')
})
