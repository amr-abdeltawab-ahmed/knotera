import { useState } from 'react'
import { useSearchParams } from 'react-router'
import type { User } from '../api/auth'
import { useCredentials, useCredentialTypes, useDeleteCredential, type CredentialSummary } from '../api/credentials'
import { ConnectLink } from '../credentials/ConnectLink'
import { CredentialDialog } from '../credentials/CredentialDialog'
import { Alert, Button, Confirm, formatTime } from '../ui'
import { AppHeader } from './AppHeader'

/** What happened at the other service; see finishConnect in the backend. */
const connectionProblems: Record<string, string> = {
  denied: 'The account was not connected because access was not allowed. Connect it again and allow every permission.',
  expired: 'The account was not connected because it took too long. Connect it again.',
  failed: 'The account could not be connected. Check the client ID and secret, then connect it again.',
}

export function CredentialsPage({ user }: { user: User }) {
  const credentials = useCredentials()
  const types = useCredentialTypes()
  const [editing, setEditing] = useState<{ id?: string } | null>(null)
  const [deleting, setDeleting] = useState<CredentialSummary | null>(null)
  const connection = useSearchParams()[0].get('connection') ?? ''
  const items = credentials.data

  return (
    <>
      <AppHeader user={user} />
      <main className="mx-auto max-w-4xl space-y-6 px-6 py-10">
        <div className="flex items-center justify-between gap-4">
          <h1 className="text-3xl font-bold tracking-tight">Credentials</h1>
          <Button look="primary" onClick={() => setEditing({})}>New credential</Button>
        </div>
        <Alert>{credentials.error?.message ?? connectionProblems[connection]}</Alert>
        {connection === 'connected' && (
          <p role="status" className="rounded-lg bg-white px-3 py-2 text-sm font-semibold text-good">
            Account connected. If you came from another tab, you can go back to it.
          </p>
        )}
        {items?.length === 0 && (
          <p className="max-w-prose text-muted">
            Save the keys and passwords your workflows need here. Steps refer to them by name, so they never appear in a workflow or its history.
          </p>
        )}
        {!!items?.length && (
          <ul className="divide-y divide-line rounded-2xl bg-white">
            {items.map((c) => {
              const type = types.data?.find((t) => t.type === c.type)
              return (
              <li key={c.id} className="flex flex-wrap items-center gap-3 px-5 py-4">
                <div className="min-w-0 flex-1">
                  <p className="truncate font-bold">{c.name}</p>
                  <p className="text-sm text-muted">{type?.label ?? c.type}, changed {formatTime(c.updated_at)}</p>
                  {type?.oauth && !c.connected && <p className="text-sm font-semibold text-bad">Not connected to an account</p>}
                </div>
                {type?.oauth && <ConnectLink id={c.id}>{c.connected ? 'Connect again' : 'Connect'}</ConnectLink>}
                <Button aria-label={`Edit ${c.name}`} onClick={() => setEditing({ id: c.id })}>Edit</Button>
                <Button aria-label={`Delete ${c.name}`} onClick={() => setDeleting(c)}>Delete</Button>
              </li>
              )
            })}
          </ul>
        )}
      </main>
      {editing && <CredentialDialog id={editing.id} onClose={() => setEditing(null)} />}
      {deleting && <DeleteDialog credential={deleting} onClose={() => setDeleting(null)} />}
    </>
  )
}

function DeleteDialog({ credential, onClose }: { credential: CredentialSummary; onClose: () => void }) {
  const remove = useDeleteCredential()
  return (
    <Confirm
      title={`Delete ${credential.name}?`}
      action="Delete credential"
      pending={remove.isPending}
      error={remove.error}
      onClose={onClose}
      onConfirm={() => remove.mutate(credential.id, { onSuccess: onClose })}
    >
      Knotera cannot recover it. Workflows that are turned off and use it will need another credential.
    </Confirm>
  )
}
