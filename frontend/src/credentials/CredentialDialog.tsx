import { useState } from 'react'
import { ApiError } from '../api/client'
import { useCredential, useCredentials, useCredentialTypes, useNeedsConnection, useSaveCredential, type Credential, type CredentialType } from '../api/credentials'
import { FieldInput } from '../editor/FieldInput'
import { Alert, Button, CopyButton, Dialog, inputClass } from '../ui'
import { ConnectLink } from './ConnectLink'

/** Creates a credential of one of the allowed types, or edits the one with the given ID. */
export function CredentialDialog({ id, allowed, onSaved, onClose }: {
  id?: string
  allowed?: string[]
  onSaved?: (credential: Credential) => void
  onClose: () => void
}) {
  const types = useCredentialTypes()
  const existing = useCredential(id)
  const error = types.error ?? existing.error
  const needsConnection = useNeedsConnection()
  const [connecting, setConnecting] = useState<Credential | null>(null)
  const choices = types.data?.filter((t) => !allowed || allowed.includes(t.type))
  const ready = choices && (!id || existing.data)
  if (connecting) return <ConnectDialog credential={connecting} onClose={onClose} />
  return (
    <Dialog title={id ? 'Edit credential' : 'New credential'} onClose={onClose}>
      {ready ? (
        <CredentialForm
          existing={existing.data}
          types={choices}
          onClose={onClose}
          onSaved={(credential) => {
            onSaved?.(credential)
            if (needsConnection(credential)) setConnecting(credential)
            else onClose()
          }}
        />
      ) : (
        <>
          <Alert>{error?.message}</Alert>
          <Button onClick={onClose}>Close</Button>
        </>
      )}
    </Dialog>
  )
}

/** The account is connected in another tab. The list refreshes when the user returns to this one. */
function ConnectDialog({ credential, onClose }: { credential: Credential; onClose: () => void }) {
  const connected = useCredentials().data?.find((c) => c.id === credential.id)?.connected
  return (
    <Dialog title={connected ? 'Account connected' : 'Connect your account'} onClose={onClose}>
      <p>
        {connected
          ? `${credential.name} is ready to use.`
          : `${credential.name} is saved. Now allow Knotera to use your account. This opens a new tab; come back here when you are done.`}
      </p>
      <div className="flex justify-end gap-2">
        {connected ? (
          <Button look="primary" onClick={onClose}>Done</Button>
        ) : (
          <>
            <Button onClick={onClose}>Later</Button>
            <ConnectLink id={credential.id} look="primary">Connect</ConnectLink>
          </>
        )}
      </div>
    </Dialog>
  )
}

const defaults = (type: CredentialType) =>
  Object.fromEntries(type.fields.map((f) => [f.name, f.default ?? (f.type === 'select' ? f.options?.[0] : '') ?? '']))

function CredentialForm({ existing, types, onSaved, onClose }: {
  existing?: Credential
  types: CredentialType[]
  onSaved: (credential: Credential) => void
  onClose: () => void
}) {
  const save = useSaveCredential(existing?.id)
  const [type, setType] = useState(types.find((t) => t.type === existing?.type) ?? types[0])
  const [name, setName] = useState(existing?.name ?? '')
  const [values, setValues] = useState<Record<string, string>>(existing?.values ?? defaults(type))
  const details = save.error instanceof ApiError ? save.error.details : []

  return (
    <form
      className="space-y-4"
      onSubmit={(event) => {
        event.preventDefault()
        event.stopPropagation()
        save.mutate({ name, type: type.type, values }, { onSuccess: onSaved })
      }}
    >
      {!existing && types.length > 1 && (
        <label className="block text-sm font-semibold">
          Type
          <select
            className={`${inputClass} mt-1 font-normal`}
            value={type.type}
            onChange={(e) => {
              const next = types.find((t) => t.type === e.target.value)!
              setType(next)
              setValues(defaults(next))
            }}
          >
            {types.map((t) => <option key={t.type} value={t.type}>{t.label}</option>)}
          </select>
        </label>
      )}
      <p className="text-muted">{type.description}. Secrets are encrypted, and nobody can read them again after saving.</p>
      {type.oauth && (
        <div className="rounded-lg bg-mist p-3">
          <p>Add this redirect address to your OAuth client:</p>
          <p className="my-1 font-mono text-xs break-all">{type.oauth.redirect_url}</p>
          <CopyButton text={type.oauth.redirect_url}>Copy address</CopyButton>
        </div>
      )}
      <label className="block text-sm font-semibold">
        Name
        <input className={`${inputClass} mt-1 font-normal`} value={name} onChange={(e) => setName(e.target.value)} maxLength={100} required autoFocus />
      </label>
      {type.fields.map((field) => (
        <FieldInput
          key={`${type.type}.${field.name}`}
          field={field}
          value={values[field.name]}
          saved={!!existing}
          error={details.find((d) => d.field === field.name)?.message}
          onChange={(value) =>
            setValues(({ [field.name]: _, ...others }) =>
              // An empty secret means "keep the saved one".
              field.type === 'secret' && existing && !value ? others : { ...others, [field.name]: String(value ?? '') },
            )
          }
        />
      ))}
      <Alert>{save.error && (details.length ? details.filter((d) => !type.fields.some((f) => f.name === d.field)).map((d) => `${d.field} ${d.message}`).join(', ') : save.error.message)}</Alert>
      <div className="flex justify-end gap-2">
        <Button onClick={onClose}>Cancel</Button>
        <Button type="submit" look="primary" disabled={save.isPending}>Save credential</Button>
      </div>
    </form>
  )
}
