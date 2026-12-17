import { useQuery } from '@tanstack/react-query'

import { useModels } from '@/features/models/queries'
import { kindOf, type Model } from '@/features/models/types'

// 透传模式使用 Gemini 目录的完整 ID，不与标准模式合并档位的管理目录取交集。
export function useCallableModels(key: string | undefined, passthrough = false) {
  const catalog = useModels()
  const listed = useQuery({
    queryKey: ['callable-models', key ?? '', passthrough],
    queryFn: async () => {
      if (passthrough) {
        const response = await fetch('/v1beta/models?pageSize=1000', {
          headers: key ? { 'x-goog-api-key': key } : {},
        })
        if (!response.ok) throw new Error(`Gemini HTTP ${response.status}`)
        const body = (await response.json()) as {
          models: {
            baseModelId: string
            displayName: string
            supportedGenerationMethods: string[]
            capabilities?: Record<string, boolean>
          }[]
        }
        const gemini: Model[] = body.models
          .filter((model) => kindOf(model) === 'chat')
          .map((model) => ({
            id: model.baseModelId,
            name: model.displayName,
            methods: model.supportedGenerationMethods,
            accounts: 0,
          }))
        return { gemini }
      }
      const response = await fetch(window.location.origin + '/v1/models', {
        headers: key ? { Authorization: 'Bearer ' + key } : {},
      })
      if (!response.ok) return { ids: [] }
      const body = (await response.json()) as { data: { id: string }[] }
      return { ids: body.data.map((item) => item.id) }
    },
  })
  const callable = new Set(listed.data?.ids ?? [])
  const models =
    listed.data?.gemini ??
    (catalog.data?.models ?? []).filter(
      (model) => kindOf(model) === 'chat' && callable.has(model.id),
    )
  return { models, isPending: catalog.isPending || listed.isPending, error: listed.error }
}
