/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { useState } from 'react'

export type SortDir = 'asc' | 'desc'

export interface ColumnSortState<K extends string> {
  key: K
  dir: SortDir
}

/**
 * Column-header sort state shared by the admin tables (routing health,
 * scope buckets): clicking the active column flips its direction, clicking
 * another column restarts at descending (hottest first — the ops default).
 */
export function useColumnSort<K extends string>(
  initial: ColumnSortState<K>
): {
  sort: ColumnSortState<K>
  toggleSort: (key: K) => void
} {
  const [sort, setSort] = useState(initial)
  const toggleSort = (key: K) =>
    setSort((cur) =>
      cur.key === key
        ? { key, dir: cur.dir === 'desc' ? 'asc' : 'desc' }
        : { key, dir: 'desc' }
    )
  return { sort, toggleSort }
}

/**
 * Sorts rows by one sortable column value. Pass an accessor per column key
 * (numbers compare numerically, strings via localeCompare); ties keep the
 * input order so re-renders stay stable.
 */
export function sortRows<T, K extends string>(
  rows: T[],
  sort: ColumnSortState<K>,
  accessor: (row: T, key: K) => number | string
): T[] {
  const copy = [...rows]
  copy.sort((a, b) => {
    const av = accessor(a, sort.key)
    const bv = accessor(b, sort.key)
    const cmp =
      typeof av === 'number' && typeof bv === 'number'
        ? av - bv
        : String(av).localeCompare(String(bv))
    return sort.dir === 'asc' ? cmp : -cmp
  })
  return copy
}
