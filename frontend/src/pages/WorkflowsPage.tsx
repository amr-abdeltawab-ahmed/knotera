import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import type { User } from '../api/auth'
import { useCreateWorkflow, useDeleteWorkflow, useWorkflows, type WorkflowSummary } from '../api/workflows'
import { Knot } from '../Knot'
import { Alert, Button, Confirm, Dialog, formatTime, inputClass } from '../ui'
import { AppHeader } from './AppHeader'

export function WorkflowsPage({ user }: { user: User }) {
  const workflows = useWorkflows()
  const [creating, setCreating] = useState(false)
  const [deleting, setDeleting] = useState<WorkflowSummary | null>(null)
  const items = workflows.data?.pages.flatMap((p) => p.items)

  return (
    <>
      <AppHeader user={user} />
      <main className="mx-auto max-w-4xl space-y-6 px-6 py-10">
        <div className="flex items-center justify-between gap-4">
          <h1 className="text-3xl font-bold tracking-tight">Workflows</h1>
          {!!items?.length && <Button look="primary" onClick={() => setCreating(true)}>New workflow</Button>}
        </div>
        <Alert>{workflows.error?.message}</Alert>

        {items?.length === 0 && (
          <section className="flex flex-col items-center rounded-2xl bg-white px-6 py-14 text-center">
            <Knot className="size-28" cord="var(--color-petrol)" gap="white" flecks="var(--color-strand)" />
            <h2 className="mt-5 text-xl font-bold tracking-tight">Tie your first two tools together</h2>
            <p className="mt-1 mb-5 max-w-sm text-muted">Choose what starts the workflow, then what should happen next.</p>
            <Button look="primary" onClick={() => setCreating(true)}>New workflow</Button>
          </section>
        )}
        {!!items?.length && (
          <ul className="divide-y divide-line rounded-2xl bg-white">
            {items.map((w) => (
              <li key={w.id} className="flex items-center gap-4 px-5 py-4">
                <span className={`w-10 text-sm font-semibold ${w.active_version === null ? 'text-muted' : 'text-good'}`}>
                  {w.active_version === null ? 'Off' : 'On'}
                </span>
                <div className="min-w-0 flex-1">
                  <Link to={`/workflows/${w.id}`} className="block truncate font-bold hover:underline">{w.name}</Link>
                  <p className="text-sm text-muted">Changed {formatTime(w.updated_at)}</p>
                </div>
                <Link to={`/workflows/${w.id}/executions`} className="text-sm font-semibold text-petrol underline underline-offset-2">History</Link>
                <Button aria-label={`Delete ${w.name}`} onClick={() => setDeleting(w)}>Delete</Button>
              </li>
            ))}
          </ul>
        )}
        {workflows.hasNextPage && (
          <Button onClick={() => workflows.fetchNextPage()} disabled={workflows.isFetchingNextPage}>Show more</Button>
        )}
      </main>
      {creating && <CreateDialog onClose={() => setCreating(false)} />}
      {deleting && <DeleteDialog workflow={deleting} onClose={() => setDeleting(null)} />}
    </>
  )
}

function CreateDialog({ onClose }: { onClose: () => void }) {
  const create = useCreateWorkflow()
  const navigate = useNavigate()
  return (
    <Dialog title="New workflow" onClose={onClose}>
      <form
        className="space-y-5"
        onSubmit={(event) => {
          event.preventDefault()
          const name = String(new FormData(event.currentTarget).get('name'))
          create.mutate(name, { onSuccess: (workflow) => navigate(`/workflows/${workflow.id}`) })
        }}
      >
        <label className="block font-semibold">
          Name
          <input className={`${inputClass} mt-1 font-normal`} name="name" placeholder="Alert on large orders" maxLength={100} required autoFocus />
        </label>
        <Alert>{create.error?.message}</Alert>
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" look="primary" disabled={create.isPending}>Create workflow</Button>
        </div>
      </form>
    </Dialog>
  )
}

function DeleteDialog({ workflow, onClose }: { workflow: WorkflowSummary; onClose: () => void }) {
  const remove = useDeleteWorkflow()
  return (
    <Confirm
      title={`Delete ${workflow.name}?`}
      action="Delete workflow"
      pending={remove.isPending}
      error={remove.error}
      onClose={onClose}
      onConfirm={() => remove.mutate(workflow.id, { onSuccess: onClose })}
    >
      This also deletes all its versions and its execution history. It cannot be undone.
    </Confirm>
  )
}
