import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import { invalidate, settingsDependents } from '@/app/sync'
import type {
  CheckLatency,
  ClientIdentitiesView,
  ClientIdentity,
  ClientIdentityTest,
  ClientUABypass,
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
  PromptMissPage,
  PromptMissTest,
  PromptMissText,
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

// useInterceptLatency 读取一段时间内出站前本地检查的耗时走势与各阶段平均耗时
export function useInterceptLatency(range: InterceptRange) {
  return useQuery({
    queryKey: [...interceptKey, 'latency', range],
    queryFn: () => api<CheckLatency>('/api/intercept/latency?range=' + encodeURIComponent(range)),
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

// useClientIdentities 读取客户端身份白名单、出厂默认与准入模式
export function useClientIdentities() {
  return useQuery({
    queryKey: [...interceptKey, 'client-identities'],
    queryFn: () => api<ClientIdentitiesView>('/api/intercept/client-identities'),
  })
}

// useSaveClientIdentities 保存并热更新客户端身份白名单，空列表表示没有任何身份获准
export function useSaveClientIdentities() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (identities: ClientIdentity[]) =>
      api<ClientIdentitiesView>('/api/intercept/client-identities', {
        method: 'PUT',
        json: { identities },
      }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: interceptKey })
    },
  })
}

// useSaveClientUABypass 保存并热更新准入 UA 豁免开关与豁免触发词，不改动身份白名单
export function useSaveClientUABypass() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (ua_bypass: ClientUABypass) =>
      api<ClientIdentitiesView>('/api/intercept/client-identities', {
        method: 'PUT',
        json: { ua_bypass },
      }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: interceptKey })
    },
  })
}

// useTestClientIdentities 用给定或当前的身份白名单与准入 UA 豁免试匹配一次请求
export function useTestClientIdentities() {
  return useMutation({
    mutationFn: (payload: {
      system: string
      user_agent?: string
      identities?: ClientIdentity[]
      ua_bypass?: ClientUABypass
    }) =>
      api<ClientIdentityTest>('/api/intercept/client-identities/test', {
        method: 'POST',
        json: payload,
      }),
  })
}

// usePromptMisses 分页读取客户端识别的待审清单，q 匹配系统提示、模型、来源与指纹，status 取 pending 或 recognized
export function usePromptMisses(q: string, status: string, limit = 50, offset = 0) {
  return useQuery({
    queryKey: [...interceptKey, 'client-prompt', q, status, limit, offset],
    queryFn: () => {
      const params = new URLSearchParams()
      if (q.trim()) params.set('q', q.trim())
      if (status) params.set('status', status)
      params.set('limit', String(limit))
      params.set('offset', String(offset))
      return api<PromptMissPage>('/api/intercept/client-prompt?' + params.toString())
    },
  })
}

// usePromptMiss 读取一条待审记录的系统提示全文与开头的几句，fingerprint 为空时不读取
export function usePromptMiss(fingerprint: string | null) {
  return useQuery({
    queryKey: [...interceptKey, 'client-prompt', 'item', fingerprint],
    queryFn: () =>
      api<PromptMissText>('/api/intercept/client-prompt/' + encodeURIComponent(fingerprint ?? '')),
    enabled: fingerprint !== null,
  })
}

// useTestPromptMiss 只读试算：把选中的句子加进现有规则后，这份系统提示能否被识别、会删去哪些句子
export function useTestPromptMiss() {
  return useMutation({
    mutationFn: (payload: { fingerprint: string; sentences: string[] }) =>
      api<PromptMissTest>('/api/intercept/client-prompt/test', { method: 'POST', json: payload }),
  })
}

// useAllowPromptMiss 把选中的句子加进自定义规则并放行，成功后重读设置（自定义规则变了）与风控数据
export function useAllowPromptMiss() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (payload: { fingerprint: string; sentences: string[]; label?: string }) =>
      api<{ allowed: boolean; recognized: boolean }>('/api/intercept/client-prompt/allow', {
        method: 'POST',
        json: payload,
      }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: ['settings'] })
      invalidate(client, settingsDependents)
    },
  })
}

// useDeletePromptMiss 删除一条待审记录
export function useDeletePromptMiss() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (fingerprint: string) =>
      api<{ deleted: boolean }>('/api/intercept/client-prompt/' + encodeURIComponent(fingerprint), {
        method: 'DELETE',
      }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: interceptKey })
    },
  })
}

// useClearPromptMisses 清空待审清单
export function useClearPromptMisses() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api<{ cleared: number }>('/api/intercept/client-prompt', { method: 'DELETE' }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: interceptKey })
    },
  })
}
