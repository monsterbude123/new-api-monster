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
import { describe, expect, test } from 'vitest'

import { buildApiParams } from '../utils'

describe('usage log filter params', () => {
  test('trims pasted text filters so a stray space cannot hide every row', () => {
    const params = buildApiParams({
      page: 1,
      pageSize: 1,
      isAdmin: true,
      columnFilters: [],
      searchParams: {
        token: ' 数宜信Buddy-刘洪伟 ',
        model: ' glm-4 ',
        username: ' alice ',
        requestId: ' req-1 ',
      },
    })
    expect(params.token_name).toBe('数宜信Buddy-刘洪伟')
    expect(params.model_name).toBe('glm-4')
    expect(params.username).toBe('alice')
    expect(params.request_id).toBe('req-1')
  })

  test('a whitespace-only text filter sends no filter param at all', () => {
    const params = buildApiParams({
      page: 1,
      pageSize: 1,
      isAdmin: false,
      columnFilters: [],
      searchParams: { token: '   ' },
    })
    expect(params.token_name).toBeUndefined()
  })

  test('keeps the type filter as number or string and internal spaces of a token name', () => {
    const fromNumber = buildApiParams({
      page: 1,
      pageSize: 1,
      isAdmin: false,
      columnFilters: [],
      searchParams: { type: 2, token: 'AI基础技术部-贾友林' },
    })
    expect(fromNumber.type).toBe(2)
    expect(fromNumber.token_name).toBe('AI基础技术部-贾友林')

    const fromString = buildApiParams({
      page: 1,
      pageSize: 1,
      isAdmin: false,
      columnFilters: [],
      searchParams: { type: '5', token: 'x' },
    })
    expect(fromString.type).toBe(5)
  })
})
