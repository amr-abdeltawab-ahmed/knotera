import { useId, useState } from 'react'
import { useCredentials, useNeedsConnection } from '../api/credentials'
import type { Field } from '../api/workflows'
import { inputClass } from '../ui'
import { ConnectLink } from './ConnectLink'
import { CredentialDialog } from './CredentialDialog'

export function CredentialInput({ field, value, error, onChange }: {
  field: Field
  value: unknown
  error?: string
  onChange: (value: unknown) => void
}) {
  const id = useId()
  const credentials = useCredentials()
  const [creating, setCreating] = useState(false)
  const usable = credentials.data?.filter((c) => field.credentials?.includes(c.type)) ?? []
  const needsConnection = useNeedsConnection()
  const chosen = usable.find((c) => c.id === value)
  const missing = credentials.isSuccess && !!value && !chosen
  const message = error ?? credentials.error?.message ?? (missing ? 'This credential no longer exists. Choose another.' : undefined)
  return (
    <div>
      <label htmlFor={id} className="mb-1 block text-sm font-semibold">
        {field.label}
        {!field.required && <span className="font-normal text-muted"> (optional)</span>}
      </label>
      <select
        id={id}
        className={inputClass}
        value={missing ? '' : String(value ?? '')}
        aria-describedby={`${id}-help`}
        aria-invalid={!!message}
        onChange={(e) => onChange(e.target.value || undefined)}
      >
        <option value="">{field.required ? 'Choose one' : 'None'}</option>
        {usable.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
      </select>
      <button type="button" className="mt-1.5 text-sm font-semibold text-petrol underline underline-offset-2" onClick={() => setCreating(true)}>
        New credential
      </button>
      {chosen && needsConnection(chosen) && (
        <div className="mt-2 flex items-center justify-between gap-3 rounded-lg bg-mist p-3 text-sm">
          <span>Not connected to an account yet.</span>
          <ConnectLink id={chosen.id}>Connect</ConnectLink>
        </div>
      )}
      <p id={`${id}-help`} className={`mt-1 text-sm ${message ? 'text-bad' : 'text-muted'}`}>{message ?? field.help}</p>
      {creating && <CredentialDialog allowed={field.credentials} onSaved={(c) => onChange(c.id)} onClose={() => setCreating(false)} />}
    </div>
  )
}
