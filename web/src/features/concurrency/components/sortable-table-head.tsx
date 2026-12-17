/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { ArrowDown, ArrowUp, ArrowUpDown } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { TableHead } from '@/components/ui/table'
import { cn } from '@/lib/utils'

import type { ColumnSortState, SortDir } from '../hooks/use-column-sort'

interface SortableTableHeadProps<K extends string> {
  label: string
  sortKey: K
  sort: ColumnSortState<K>
  onToggle: (key: K) => void
  alignRight?: boolean
  /** Optional trailing help icon (e.g. a CircleHelp tooltip trigger). */
  help?: ReactNode
}

/**
 * One clickable column head of the admin tables: the active column shows
 * its direction arrow, inactive ones a muted double arrow. Clicking flips
 * asc/desc on the active column and restarts desc on a new one (see
 * useColumnSort).
 */
export function SortableTableHead<K extends string>(
  props: SortableTableHeadProps<K>
) {
  const { t } = useTranslation()
  const active = props.sort.key === props.sortKey
  const dir: SortDir = active ? props.sort.dir : 'desc'
  let Icon = ArrowUpDown
  if (active) {
    Icon = dir === 'asc' ? ArrowUp : ArrowDown
  }
  return (
    <TableHead className={props.alignRight ? 'text-right' : undefined}>
      <span
        className={cn(
          'inline-flex items-center gap-0.5',
          props.alignRight && 'flex-row-reverse'
        )}
      >
        <button
          type='button'
          onClick={() => props.onToggle(props.sortKey)}
          aria-label={t('Sort by {{column}}', { column: props.label })}
          title={t('Sort by {{column}}', { column: props.label })}
          className={cn(
            'hover:text-foreground inline-flex items-center gap-0.5',
            active ? 'text-foreground' : 'text-muted-foreground'
          )}
        >
          {props.label}
          <Icon aria-hidden='true' className='size-3' />
        </button>
        {props.help}
      </span>
    </TableHead>
  )
}
