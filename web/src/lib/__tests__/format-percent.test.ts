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
import { expect, test } from 'vitest'

import { toIntlLocale } from '@/i18n/languages'

import { formatPercent } from '../format'

// The cache hit rate badge and the per-row cache ratio are shown in the
// interface language, so every language must render its own percentage
// shape — a French reader sees "33,33 %", not "33.33%".
test.each([
  ['en', '60%', '33.33%'],
  ['zhCN', '60%', '33.33%'],
  ['zhTW', '60%', '33.33%'],
  ['fr', '60 %', '33,33 %'],
  ['ru', '60 %', '33,33 %'],
  ['ja', '60%', '33.33%'],
  ['vi', '60%', '33,33%'],
])(
  'formatPercent writes the cache hit rate in %s as %s and %s',
  (language, whole, fractional) => {
    const locale = toIntlLocale(language)
    expect(formatPercent(60, locale)).toBe(whole)
    expect(formatPercent(33.333, locale)).toBe(fractional)
  }
)

test('formatPercent falls back to the runtime locale for an illegal language', () => {
  expect(toIntlLocale('not a language')).toBeUndefined()
  expect(formatPercent(60, toIntlLocale('not a language'))).toMatch(/60\s?%/)
})

test('formatPercent reports a missing value as a dash', () => {
  expect(formatPercent(null)).toBe('-')
  expect(formatPercent(undefined)).toBe('-')
})
