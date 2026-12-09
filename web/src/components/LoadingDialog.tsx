import { CoinLoader } from '@/components/CoinLoader'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'

export function LoadingDialog({ open, label, onCloseAutoFocus }: { open: boolean; label: string; onCloseAutoFocus?: (e: Event) => void }) {
  return (
    <ResponsiveDialog open={open} onOpenChange={() => {}} title={label} dismissible={false} hideHeader onCloseAutoFocus={onCloseAutoFocus}>
      <div className="pt-2 pb-8">
        <CoinLoader label={label} />
      </div>
    </ResponsiveDialog>
  )
}
