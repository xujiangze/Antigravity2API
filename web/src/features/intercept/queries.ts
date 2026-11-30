import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import type {
  DeviceBan,
  DevicesResponse,
  DistillConfig,
  DistillView,
  HardRegexConfig,
  HardRegexView,
  InterceptFeedResponse,
  InterceptOverview,
  InterceptRange,
  InterceptStats,
  NSFWConfig,
  NSFWView,
  RefusalPage,
  TestInterceptInput,
  TestInterceptResult,
} from '@/features/intercept/types'
import { api } from '@/lib/api'

export const interceptKey = ['intercept'] as const

export function useInterceptOverview() {
  return useQuery({
    queryKey: [...interceptKey, 'overview'],
    queryFn: async () => (await api<{ overview: InterceptOverview }>('/api/intercept')).overview,
  })
}

export function useInterceptStats(range: InterceptRange) {
  return useQuery({
    queryKey: [...interceptKey, 'stats', range],
    queryFn: () => api<InterceptStats>('/api/intercept/stats?range=' + encodeURIComponent(range)),
  })
}

export function useInterceptFeed(range: InterceptRange, gate: string, limit = 100) {
  return useQuery({
    queryKey: [...interceptKey, 'feed', range, gate, limit],
    queryFn: () => {
      const params = new URLSearchParams({
        range,
        gate,
        limit: String(limit),
      })
      return api<InterceptFeedResponse>('/api/intercept/feed?' + params.toString())
    },
  })
}

export function useDistillConfig() {
  return useQuery({
    queryKey: [...interceptKey, 'distill'],
    queryFn: () => api<DistillView>('/api/intercept/distill'),
  })
}

export function useSaveDistillConfig() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (payload: DistillConfig) =>
      api<DistillView>('/api/intercept/distill', { method: 'PUT', json: payload }),
    onSuccess: async (data) => {
      client.setQueryData([...interceptKey, 'distill'], data)
      await client.invalidateQueries({ queryKey: [...interceptKey, 'overview'] })
    },
  })
}

export function useResetDistillConfig() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: () => api<DistillView>('/api/intercept/distill/reset', { method: 'POST' }),
    onSuccess: async (data) => {
      client.setQueryData([...interceptKey, 'distill'], data)
      await client.invalidateQueries({ queryKey: [...interceptKey, 'overview'] })
    },
  })
}

export function useNSFWConfig() {
  return useQuery({
    queryKey: [...interceptKey, 'nsfw'],
    queryFn: () => api<NSFWView>('/api/intercept/nsfw'),
  })
}

export function useSaveNSFWConfig() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (payload: NSFWConfig) =>
      api<NSFWView>('/api/intercept/nsfw', { method: 'PUT', json: payload }),
    onSuccess: async (data) => {
      client.setQueryData([...interceptKey, 'nsfw'], data)
      await client.invalidateQueries({ queryKey: [...interceptKey, 'overview'] })
    },
  })
}

export function useResetNSFWConfig() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: () => api<NSFWView>('/api/intercept/nsfw/reset', { method: 'POST' }),
    onSuccess: async (data) => {
      client.setQueryData([...interceptKey, 'nsfw'], data)
      await client.invalidateQueries({ queryKey: [...interceptKey, 'overview'] })
    },
  })
}

export function useHardRegexConfig() {
  return useQuery({
    queryKey: [...interceptKey, 'hard-regex'],
    queryFn: () => api<HardRegexView>('/api/intercept/hard-regex'),
  })
}

export function useSaveHardRegexConfig() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (payload: HardRegexConfig) =>
      api<HardRegexView>('/api/intercept/hard-regex', { method: 'PUT', json: payload }),
    onSuccess: async (data) => {
      client.setQueryData([...interceptKey, 'hard-regex'], data)
      await client.invalidateQueries({ queryKey: [...interceptKey, 'overview'] })
    },
  })
}

export function useResetHardRegexConfig() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: () => api<HardRegexView>('/api/intercept/hard-regex/reset', { method: 'POST' }),
    onSuccess: async (data) => {
      client.setQueryData([...interceptKey, 'hard-regex'], data)
      await client.invalidateQueries({ queryKey: [...interceptKey, 'overview'] })
    },
  })
}

export function useTestIntercept() {
  return useMutation({
    mutationFn: (payload: TestInterceptInput) =>
      api<TestInterceptResult>('/api/intercept/test', { method: 'POST', json: payload }),
  })
}

export function useInterceptRefusals(q: string, track: string, limit = 50, offset = 0) {
  return useQuery({
    queryKey: [...interceptKey, 'refusals', q, track, limit, offset],
    queryFn: () => {
      const params = new URLSearchParams()
      if (q.trim()) params.set('q', q.trim())
      if (track) params.set('track', track)
      params.set('limit', String(limit))
      params.set('offset', String(offset))
      return api<RefusalPage>('/api/intercept/refusals?' + params.toString())
    },
  })
}

export function useInterceptDevices(q: string, limit = 50, offset = 0) {
  return useQuery({
    queryKey: [...interceptKey, 'devices', q, limit, offset],
    queryFn: () => {
      const params = new URLSearchParams()
      if (q.trim()) params.set('q', q.trim())
      params.set('limit', String(limit))
      params.set('offset', String(offset))
      return api<DevicesResponse>('/api/intercept/devices?' + params.toString())
    },
  })
}

export function useDeleteRefusal() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (fingerprint: string) =>
      api<{ deleted: boolean }>('/api/intercept/refusals/' + encodeURIComponent(fingerprint), {
        method: 'DELETE',
      }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: interceptKey })
    },
  })
}

export function useClearRefusals() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: () => api<{ cleared: number }>('/api/intercept/refusals', { method: 'DELETE' }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: interceptKey })
    },
  })
}

export function useBanDevice() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (payload: { device_id: string; label?: string; reason?: string }) =>
      api<DeviceBan>('/api/intercept/devices', { method: 'POST', json: payload }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: interceptKey })
    },
  })
}

export function useUnbanDevice() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (deviceId: string) =>
      api<{ unbanned: boolean }>('/api/intercept/devices/' + encodeURIComponent(deviceId), {
        method: 'DELETE',
      }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: interceptKey })
    },
  })
}

export function useClearDeviceBans() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: () => api<{ cleared: number }>('/api/intercept/devices', { method: 'DELETE' }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: interceptKey })
    },
  })
}
