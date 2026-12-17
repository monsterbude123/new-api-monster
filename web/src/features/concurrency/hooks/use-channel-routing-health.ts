/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/

import { useQuery, type UseQueryResult } from '@tanstack/react-query'

import { getChannelRoutingHealth } from '../api'
import type {
  ChannelRoutingHealthRow,
  ChannelThroughputBucketPoint,
} from '../lib/concurrency-transform'

/** What the routing-health card consumes from the query. */
export interface RoutingHealthQuery {
  rows: ChannelRoutingHealthRow[]
  series: ChannelThroughputBucketPoint[]
}

/**
 * Polls GET /api/concurrency/routing-health with the same 3s cadence,
 * staleTime, retry and focus policy as useConcurrencySnapshot. The EWMA
 * columns stay live-only state; `windowSeconds` only selects the span the
 * req/min / tokens/s columns (and the line-view series) aggregate, so it is
 * part of the query key — picking a page window refetches with that span.
 * `undefined` means the rolling backend default (15m).
 */
export function useChannelRoutingHealth(
  windowSeconds?: number
): UseQueryResult<RoutingHealthQuery> {
  const normalized = windowSeconds ? Math.round(windowSeconds) : 0
  return useQuery({
    queryKey: ['concurrency', 'routing-health', normalized],
    queryFn: () => getChannelRoutingHealth(normalized || undefined, true),
    refetchInterval: 3000,
    staleTime: 1500,
    refetchOnWindowFocus: false,
    retry: 1,
  })
}
