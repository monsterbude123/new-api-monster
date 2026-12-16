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
import {
  getCoreRowModel,
  useReactTable,
  flexRender,
} from '@tanstack/react-table'
import { render, screen } from '@testing-library/react'
import { expect, it } from 'vitest'

import type { UsageLog } from '../../data/schema'
import { useCommonLogsColumns } from '../columns/common-logs-columns'

// The token column shows how much of the request's input the prompt cache
// served, next to the cached token counts.
function makeLog(props: {
  promptTokens: number
  completionTokens: number
  other: Record<string, unknown>
}): UsageLog {
  return {
    id: 1,
    user_id: 1,
    created_at: 1,
    type: 2,
    content: '',
    username: 'user',
    token_name: 'token',
    model_name: 'model',
    quota: 5000,
    prompt_tokens: props.promptTokens,
    completion_tokens: props.completionTokens,
    use_time: 0,
    is_stream: false,
    channel: 1,
    channel_name: '',
    token_id: 1,
    group: 'default',
    ip: '',
    other: JSON.stringify(props.other),
    request_id: 'req-1',
    upstream_request_id: '',
  }
}

function TokenCell(props: { log: UsageLog }) {
  const table = useReactTable({
    data: [props.log],
    columns: useCommonLogsColumns(true, false),
    getCoreRowModel: getCoreRowModel(),
  })
  const cell = table
    .getRowModel()
    .rows[0]
    .getAllCells()
    .find((item) => item.column.id === 'prompt_tokens')
  if (!cell) throw new Error('The log must have a token column')
  return flexRender(cell.column.columnDef.cell, cell.getContext())
}

function renderTokenCell(log: UsageLog) {
  return render(<TokenCell log={log} />)
}

it('shows the cache hit rate next to the cached read tokens', () => {
  renderTokenCell(
    makeLog({
      promptTokens: 1200,
      completionTokens: 800,
      other: { cache_tokens: 300, cache_creation_tokens_5m: 200 },
    })
  )
  // 300 cached read tokens over 1700 input tokens (1200 prompt + 300 cache
  // read + 200 cache write).
  expect(screen.getByText('17.65%')).toBeVisible()
})

it('shows the cache hit rate on a write-only row', () => {
  renderTokenCell(
    makeLog({
      promptTokens: 619,
      completionTokens: 1110,
      other: { cache_creation_tokens: 103872 },
    })
  )
  // Nothing was read from the cache, so the hit rate is zero.
  expect(screen.getByText('0%')).toBeVisible()
})

it('omits the cache hit rate when the request carries no cache token', () => {
  renderTokenCell(
    makeLog({
      promptTokens: 100,
      completionTokens: 50,
      other: {},
    })
  )
  expect(screen.queryByText(/%/)).not.toBeInTheDocument()
})
