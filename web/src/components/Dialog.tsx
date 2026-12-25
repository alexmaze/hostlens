import { useLayoutEffect, useRef, type ComponentProps } from 'react'

export function Dialog({ onDismiss, ...props }: ComponentProps<'dialog'> & { onDismiss: () => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  useLayoutEffect(() => {
    const dialog = ref.current!
    dialog.showModal()
    return () => dialog.close()
  }, [])
  return (
    <dialog
      {...props}
      ref={ref}
      onCancel={(e) => {
        e.preventDefault()
        onDismiss()
      }}
    />
  )
}
