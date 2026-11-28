import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import type {
  DeviceBan,
  DevicesResponse,
  InterceptOverview,
  RefusalPage,
} from '@/features/intercept/types'
import { api } from '@/lib/api'

export const interceptKey = ['intercept'] as const

export function useInterceptOverview() {
  return useQuery({
    queryKey: [...interceptKey, 'overview'],
    queryFn: async () => (await api<{ overview: InterceptOverview }>('/api/intercept')).overview,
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
