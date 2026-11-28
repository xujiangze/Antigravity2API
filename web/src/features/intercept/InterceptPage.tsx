import { useQueryClient } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { useState } from 'react'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { PageHeader } from '@/components/ui/page'
import { dots, StatCards } from '@/components/ui/stats'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { DevicesTab } from '@/features/intercept/DevicesTab'
import { InterceptPolicyCard } from '@/features/intercept/InterceptPolicyCard'
import { interceptKey, useInterceptOverview } from '@/features/intercept/queries'
import { RefusalsTab } from '@/features/intercept/RefusalsTab'
import { fill, useMessages } from '@/lib/i18n'

export function InterceptPage() {
  const m = useMessages('intercept')
  const client = useQueryClient()
  const overview = useInterceptOverview()
  const [tab, setTab] = useState('refusals')

  const data = overview.data

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title={m.title}
        description={m.description}
        actions={
          <Button
            size="sm"
            loading={overview.isFetching}
            onClick={() => {
              void client.invalidateQueries({ queryKey: interceptKey })
            }}
          >
            <RefreshCw size={16} aria-hidden />
            {m.refresh}
          </Button>
        }
      />

      <StatCards
        items={[
          {
            key: 'status',
            label: m.statStatus,
            value: data ? (
              <Badge tone={data.enabled ? 'success' : 'neutral'}>
                {data.enabled ? m.statusEnabled : m.statusDisabled}
              </Badge>
            ) : (
              '—'
            ),
            detail: data
              ? dots(
                  fill(m.statRulesDetail, {
                    builtin: data.builtin_hard_rules,
                    custom: data.custom_hard_rules,
                  }),
                )
              : [],
          },
          {
            key: 'refusals',
            label: m.statRefusals,
            value: data ? data.refusal_count : '—',
            detail: data
              ? dots(
                  fill(m.statRefusalsDetail, {
                    user: data.user_refusal_count,
                    system: data.system_refusal_count,
                    hits: data.total_refusal_hits,
                  }),
                )
              : [],
          },
          {
            key: 'banned',
            label: m.statBanned,
            value: data ? data.banned_device_count : '—',
            detail: data ? dots(fill(m.statBannedDetail, { hits: data.total_ban_hits })) : [],
          },
          {
            key: 'active',
            label: m.statActive,
            value: data ? data.active_strike_devices : '—',
            detail: [m.statActiveDetail],
          },
        ]}
      />

      <Tabs value={tab} onValueChange={setTab} className="flex flex-col gap-4">
        <TabsList>
          <TabsTrigger value="refusals">{m.tabRefusals}</TabsTrigger>
          <TabsTrigger value="devices">{m.tabDevices}</TabsTrigger>
          <TabsTrigger value="policy">{m.tabPolicy}</TabsTrigger>
        </TabsList>

        <TabsContent value="refusals">
          <RefusalsTab />
        </TabsContent>
        <TabsContent value="devices">
          <DevicesTab />
        </TabsContent>
        <TabsContent value="policy">
          <InterceptPolicyCard />
        </TabsContent>
      </Tabs>
    </div>
  )
}
