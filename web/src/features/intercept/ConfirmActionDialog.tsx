import { Button } from '@/components/ui/button'
import { Dialog, DialogContent } from '@/components/ui/dialog'

export function ConfirmActionDialog({
  open,
  onOpenChange,
  title,
  description,
  closeLabel,
  cancelLabel,
  confirmLabel,
  loading,
  onConfirm,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  description: string
  closeLabel: string
  cancelLabel: string
  confirmLabel: string
  loading: boolean
  onConfirm: () => void
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        title={title}
        description={description}
        closeLabel={closeLabel}
        footer={
          <div className="flex justify-end gap-2">
            <Button
              variant="secondary"
              onClick={() => {
                onOpenChange(false)
              }}
            >
              {cancelLabel}
            </Button>
            <Button variant="primary" loading={loading} onClick={onConfirm}>
              {confirmLabel}
            </Button>
          </div>
        }
      >
        <span />
      </DialogContent>
    </Dialog>
  )
}
