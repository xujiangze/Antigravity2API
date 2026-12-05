import { LogOut } from 'lucide-react'
import { useState } from 'react'

import { Button } from '@/components/ui/button'
import { toast } from '@/components/ui/toast'
import { Tooltip } from '@/components/ui/tooltip'
import { ConfirmActionDialog } from '@/features/intercept/ConfirmActionDialog'
import { useLogoutOthers, useSession } from '@/features/service/queries'
import { formatNumber } from '@/lib/format'
import { fill, useI18n, useMessages } from '@/lib/i18n'

// LogoutOthersRow 是设置 › 远程访问中的「退出其他设备」：撤销除当前会话外的全部管理会话，本机访问时撤销全部；没有其他会话时不能点
export function LogoutOthersRow() {
  const m = useMessages('settings')
  const app = useMessages('app')
  const { locale } = useI18n()
  const session = useSession()
  const logout = useLogoutOthers()
  const [confirming, setConfirming] = useState(false)
  // others 是除当前会话外仍有效的管理会话数，本机访问时即全部
  const others = session.data?.other_sessions ?? 0
  const count =
    others > 0
      ? fill(m.logoutOthersCount, { count: formatNumber(others, locale) })
      : m.logoutOthersNone
  return (
    <>
      <div className="@container border-t border-border py-4 first:border-t-0">
        <div className="flex flex-col gap-3 @min-[720px]:flex-row @min-[720px]:items-start @min-[720px]:justify-between @min-[720px]:gap-8">
          <div className="flex min-w-0 flex-col gap-1 @min-[720px]:max-w-prose">
            <span className="text-base font-medium">{m.logoutOthers}</span>
            <p className="text-sm text-foreground-muted">
              {session.data?.local ? m.logoutOthersLocalHint : m.logoutOthersHint}
            </p>
          </div>
          <div className="flex w-full shrink-0 items-center justify-between gap-3 @min-[720px]:w-field">
            <span className="text-sm text-foreground-muted">{count}</span>
            <Tooltip disabledReason={others === 0 && m.logoutOthersNone}>
              <Button
                size="sm"
                disabled={others === 0}
                onClick={() => {
                  setConfirming(true)
                }}
              >
                <LogOut size={16} aria-hidden />
                {m.logoutOthersAction}
              </Button>
            </Tooltip>
          </div>
        </div>
      </div>
      <ConfirmActionDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={m.logoutOthersTitle}
        description={m.logoutOthersDescription}
        closeLabel={app.closeDialog}
        cancelLabel={m.logoutOthersCancel}
        confirmLabel={m.logoutOthersAction}
        loading={logout.isPending}
        onConfirm={() => {
          logout.mutate(undefined, {
            onSuccess: () => {
              setConfirming(false)
              toast({ tone: 'success', title: m.logoutOthersDone })
            },
            onError: (error) => {
              setConfirming(false)
              toast({ tone: 'error', title: error.message })
            },
          })
        }}
      />
    </>
  )
}
