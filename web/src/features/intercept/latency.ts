import { CHECK_STAGES, type CheckStageKey } from '@/features/intercept/types'
import type { CheckTiming } from '@/features/requests/types'

// stageKeys 把关卡标识对应到本地检查的阶段
const stageKeys: Record<CheckStageKey, string> = {
  scan: 'latencyStageScan',
  prepare: 'latencyStagePrepare',
  wait: 'latencyStageWait',
  distill: 'gateDistill',
  nsfw: 'gateNsfw',
  hard: 'gateHardRegex',
  refusal: 'gateRefusal',
  client: 'gateClientPrompt',
}

// checkStageLabel 返回本地检查一个阶段在界面上的名称，m 是风控页的文案
export function checkStageLabel(m: Record<string, string>, stage: CheckStageKey): string {
  return m[stageKeys[stage]] ?? stage
}

// checkStagesOf 按执行顺序列出一条耗时记录里大于 0 的阶段与耗时（微秒）
export function checkStagesOf(timing: CheckTiming): { stage: CheckStageKey; us: number }[] {
  return CHECK_STAGES.flatMap((stage) => {
    const us = timing[stage] ?? 0
    return us > 0 ? [{ stage, us }] : []
  })
}
