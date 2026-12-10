import { Toast, toast as heroToast } from '@heroui/react'

export const toast = { success: heroToast.success, error: heroToast.danger, warning: heroToast.warning }

export function Toaster() {
  return <Toast.Provider placement="top end" width={340} maxVisibleToasts={2} gap={8} hotkey={[]} aria-label="通知" />
}
