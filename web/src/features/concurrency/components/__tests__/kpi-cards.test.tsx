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
import { render, screen } from '@testing-library/react'
import { describe, expect, test } from 'vitest'

import type { ConcurrencyScopeSnapshot } from '../../lib/concurrency-transform'
import { KpiCards } from '../kpi-cards'

const SCOPES: ConcurrencyScopeSnapshot[] = [
  {
    scope: 'user:25:*',
    kind: 'user',
    subjectId: 25,
    model: '*',
    current: 3,
    limit: 5,
    utilization: 0.6,
    lastUpdatedAt: 1,
  },
  {
    scope: 'user:30:*',
    kind: 'user',
    subjectId: 30,
    model: '*',
    current: 1,
    limit: 5,
    utilization: 0.2,
    lastUpdatedAt: 1,
  },
  {
    scope: 'user:48:*',
    kind: 'user',
    subjectId: 48,
    model: '*',
    current: 1,
    limit: 5,
    utilization: 0.2,
    lastUpdatedAt: 1,
  },
]

function renderKpi(props: Parameters<typeof KpiCards>[0]) {
  return render(<KpiCards {...props} />)
}

describe('KpiCards combined gauge', () => {
  test('renders the four metrics as one compact strip with values', () => {
    renderKpi({ scopes: SCOPES })

    // The gauge aggregates the user axis only: 5 in-flight / 15 capped,
    // mean utilisation 33%, no over-limit bucket.
    expect(screen.getByText('Total in-flight requests')).toBeInTheDocument()
    expect(screen.getByText('15')).toBeInTheDocument()
    expect(screen.getByText('33%')).toBeInTheDocument()
    expect(screen.getAllByText('0').length).toBeGreaterThan(0)
    expect(screen.getByRole('progressbar', { name: '33%' })).toBeInTheDocument()
  })

  test('keeps the long metric explanations out of the permanent strip', () => {
    renderKpi({ scopes: SCOPES })

    expect(
      screen.queryByText(
        'Unique in-flight requests across every active user bucket.'
      )
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText(
        'Mean of capped-bucket utilisation. 0% means no caps are currently in use.'
      )
    ).not.toBeInTheDocument()
  })

  test('marks the over-limit cell when a bucket exceeds its cap', () => {
    const overLimit = SCOPES.map((s) => ({ ...s, current: s.limit + 1 }))
    renderKpi({ scopes: overLimit })

    expect(screen.getByText('3')).toBeInTheDocument()
  })

  test('shows the bounded-queue depth as its own live tile', () => {
    renderKpi({ scopes: SCOPES, queued: 4 })

    expect(screen.getByText('Queued')).toBeInTheDocument()
    expect(screen.getByText('4')).toBeInTheDocument()
  })

  test('derives the window peak-queued tile from history points', () => {
    renderKpi({
      scopes: SCOPES,
      windowPoints: [
        { t: 1000, inFlight: 4, rejections: 0, queued: 2 },
        { t: 4000, inFlight: 2, rejections: 0, queued: 9 },
        { t: 7000, inFlight: 1, rejections: 0 },
      ],
    })

    expect(screen.getByText('Peak queued')).toBeInTheDocument()
    expect(screen.getByText('9')).toBeInTheDocument()
  })
})
