import { useEffect, useRef, useState, type ComponentProps, type ReactNode } from 'react'

const buttonStyles = {
  primary: 'bg-petrol text-white hover:bg-petrol-deep',
  plain: 'border border-line bg-white hover:border-petrol',
  danger: 'bg-bad text-white hover:brightness-90',
}

export const buttonClass = (look: keyof typeof buttonStyles = 'plain') =>
  `inline-flex items-center justify-center gap-2 rounded-lg px-3.5 py-2 text-sm font-semibold whitespace-nowrap transition-colors disabled:opacity-50 ${buttonStyles[look]}`

export function Button({ look = 'plain', className = '', ...props }: ComponentProps<'button'> & { look?: keyof typeof buttonStyles }) {
  return (
    <button
      type="button"
      className={`${buttonClass(look)} ${className}`}
      {...props}
    />
  )
}

export const inputClass =
  'w-full rounded-lg border border-line bg-white px-3 py-2 text-sm placeholder:text-muted hover:border-petrol'

/** A problem the person should know about. Renders nothing without a message. */
export function Alert({ children }: { children?: ReactNode }) {
  if (!children) return null
  return (
    <div role="alert" className="rounded-lg border border-bad/30 bg-bad/8 px-3 py-2 text-sm text-bad">
      {children}
    </div>
  )
}

export function Dialog({ title, children, onClose }: { title: string; children: ReactNode; onClose: () => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const dialog = ref.current
    dialog?.showModal()
    return () => dialog?.close()
  }, [])
  return (
    <dialog
      ref={ref}
      aria-label={title}
      onCancel={(event) => {
        event.preventDefault()
        onClose()
      }}
      className="m-auto max-h-[90dvh] w-full max-w-md overflow-y-auto rounded-2xl bg-white p-6 text-ink backdrop:bg-ink/50"
    >
      <h2 className="text-xl font-bold tracking-tight">{title}</h2>
      <div className="mt-3 space-y-5 text-sm leading-relaxed">{children}</div>
    </dialog>
  )
}

/** Asks before doing something that is hard to undo. */
export function Confirm({ title, children, action, pending, error, onConfirm, onClose }: {
  title: string
  children: ReactNode
  action: string
  pending?: boolean
  error?: Error | null
  onConfirm: () => void
  onClose: () => void
}) {
  return (
    <Dialog title={title} onClose={onClose}>
      <p>{children}</p>
      <Alert>{error?.message}</Alert>
      <div className="flex justify-end gap-2">
        <Button onClick={onClose} autoFocus>Cancel</Button>
        <Button look="danger" onClick={onConfirm} disabled={pending}>{action}</Button>
      </div>
    </Dialog>
  )
}

export function CopyButton({ text, children = 'Copy', className }: { text: string; children?: ReactNode; className?: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <button
      type="button"
      className={className ?? 'text-sm font-semibold text-petrol underline underline-offset-2'}
      onClick={() =>
        navigator.clipboard.writeText(text).then(() => {
          setCopied(true)
          setTimeout(() => setCopied(false), 1500)
        })
      }
    >
      {copied ? 'Copied' : children}
    </button>
  )
}

const statusLooks: Record<string, { label: string; mark: string; className: string }> = {
  queued: { label: 'Queued', mark: '○', className: 'text-muted' },
  running: { label: 'Running', mark: '◐', className: 'text-petrol' },
  waiting: { label: 'Waiting', mark: '◔', className: 'text-petrol' },
  succeeded: { label: 'Succeeded', mark: '✓', className: 'text-good' },
  failed: { label: 'Failed', mark: '✕', className: 'text-bad' },
  cancelled: { label: 'Cancelled', mark: '⊘', className: 'text-muted' },
  skipped: { label: 'Skipped', mark: '–', className: 'text-muted' },
}

/** Uses a symbol and text as well as colour. */
export function Status({ status }: { status: string }) {
  const look = statusLooks[status]
  return (
    <span className={`inline-flex items-center gap-1.5 text-sm font-semibold ${look.className}`}>
      <span aria-hidden className="w-3.5 text-center">{look.mark}</span>
      {look.label}
    </span>
  )
}

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' })
export const formatTime = (iso: string) => dateTime.format(new Date(iso))

export function formatDuration(from: string, to: string) {
  const ms = Math.max(0, Date.parse(to) - Date.parse(from))
  if (ms < 1000) return `${ms} ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`
  return `${Math.floor(ms / 60_000)} min ${Math.round((ms % 60_000) / 1000)} s`
}
