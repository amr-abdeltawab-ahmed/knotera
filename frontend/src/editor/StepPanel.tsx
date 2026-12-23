import { useState } from 'react'
import { useChangeWorkflow, type NodeType, type Workflow } from '../api/workflows'
import { CredentialInput } from '../credentials/CredentialInput'
import { Button, Confirm, CopyButton, formatTime, inputClass } from '../ui'
import { FieldInput } from './FieldInput'
import { dataNames, upstream, type StepNode } from './graph'
import { useEditor } from './store'

export function StepPanel({ node, type, workflow }: { node: StepNode; type?: NodeType; workflow: Workflow }) {
  const { step } = node.data
  const { update, select, remove } = useEditor.getState()
  const problems = useEditor((s) => s.problems).filter((p) => p.node_id === step.id)

  return (
    <aside aria-label="Step settings" className="absolute inset-y-0 right-0 z-10 w-full max-w-sm space-y-5 overflow-y-auto border-l border-line bg-white p-5 sm:static sm:w-88 sm:shrink-0">
      <div className="flex items-start justify-between gap-3">
        <div>
          <h2 className="text-lg font-bold tracking-tight">{type?.label ?? step.type}</h2>
          <p className="text-sm text-muted">{type?.description ?? 'This step type is not available on this server.'}</p>
        </div>
        <Button className="px-2.5 py-1" onClick={() => select(null)}>Close</Button>
      </div>

      {problems.filter((p) => !p.field).map((p) => <p key={p.message} className="text-sm text-bad">{p.message}</p>)}

      <label className="block text-sm font-semibold">
        Name
        <input className={`${inputClass} mt-1 font-normal`} value={step.name} maxLength={100} onChange={(e) => update(step.id, { name: e.target.value })} />
      </label>

      {step.type === 'webhook' && <WebhookDetails workflow={workflow} />}

      {type?.fields.map((field) => {
        const Input = field.type === 'credential' ? CredentialInput : FieldInput
        return (
          <Input
            key={field.name}
            field={field}
            value={step.config[field.name]}
            error={problems.find((p) => p.field === field.name)?.message}
            onChange={(value) => update(step.id, { config: { ...step.config, [field.name]: value } })}
          />
        )
      })}

      {step.type === 'schedule' && (
        <p className="text-sm text-muted">
          {workflow.next_run_at
            ? `The live version runs next on ${formatTime(workflow.next_run_at)}, in your local time.`
            : 'Turn the workflow on to start the schedule.'}
        </p>
      )}
      {type && type.kind !== 'trigger' && <AvailableData id={step.id} />}
      {type?.kind === 'action' && <RunSettings node={node} />}

      <Button className="w-full text-bad" onClick={() => remove(step.id)}>Remove step</Button>
    </aside>
  )
}

function AvailableData({ id }: { id: string }) {
  const edges = useEditor((s) => s.edges)
  const nodes = useEditor((s) => s.nodes)
  const names = upstream(edges, id).flatMap((source) => {
    const step = nodes.find((n) => n.id === source)?.data.step
    return step ? dataNames(step, id, edges) : []
  })
  return (
    <section>
      <h3 className="text-sm font-semibold">Data from earlier steps</h3>
      {names.length ? (
        <>
          <p className="mt-1 text-sm text-muted">
            Select a name to copy it. Outside a condition, wrap it in braces: <code>{'{{ trigger.body.id }}'}</code>
          </p>
          <ul className="mt-2 flex flex-wrap gap-1.5">
            {names.map((name) => (
              <li key={name}>
                <CopyButton text={name} className="rounded-md bg-mist px-2 py-1 font-mono text-xs hover:bg-line">{name}</CopyButton>
              </li>
            ))}
          </ul>
        </>
      ) : (
        <p className="mt-1 text-sm text-muted">Connect this step to an earlier one to use its data.</p>
      )}
    </section>
  )
}

function RunSettings({ node: { data: { step } } }: { node: StepNode }) {
  const update = useEditor((s) => s.update)
  const attempts = step.max_attempts || 1
  const number = (value: string, max: number) => Math.min(max, Math.max(1, Math.trunc(Number(value)) || 1))
  return (
    <section className="grid grid-cols-2 gap-3">
      <label className="text-sm font-semibold">
        Attempts
        <select className={`${inputClass} mt-1 font-normal`} value={attempts} onChange={(e) => update(step.id, { max_attempts: Number(e.target.value) })}>
          <option value={1}>1, no retries</option>
          {[2, 3, 4, 5].map((n) => <option key={n}>{n}</option>)}
        </select>
      </label>
      <label className="text-sm font-semibold">
        Time limit (seconds)
        <input
          className={`${inputClass} mt-1 font-normal`}
          type="number"
          min={1}
          max={300}
          value={step.timeout_seconds || 30}
          onChange={(e) => update(step.id, { timeout_seconds: number(e.target.value, 300) })}
        />
      </label>
      <p className="col-span-2 text-sm text-muted">
        {attempts > 1
          ? 'With retries, this action can happen more than once if a response is lost. Use them only if repeating it is safe.'
          : 'This action happens at most once. If it is interrupted, the execution fails and you decide what to do.'}
      </p>
    </section>
  )
}

function WebhookDetails({ workflow }: { workflow: Workflow }) {
  const change = useChangeWorkflow(workflow.id)
  const [confirming, setConfirming] = useState(false)
  const example = `curl -X POST '${workflow.webhook_url}' \\\n  -H 'Content-Type: application/json' \\\n  -d '{"id": 1, "amount": 150}'`
  return (
    <section className="space-y-3">
      <div>
        <h3 className="text-sm font-semibold">URL</h3>
        <p data-testid="webhook-url" className="mt-1 rounded-lg bg-mist p-2.5 font-mono text-xs break-all">{workflow.webhook_url}</p>
        <div className="mt-1.5 flex flex-wrap gap-4">
          <CopyButton text={workflow.webhook_url}>Copy URL</CopyButton>
          <CopyButton text={example}>Copy curl example</CopyButton>
          <button className="text-sm font-semibold text-petrol underline underline-offset-2" onClick={() => setConfirming(true)}>Replace URL</button>
        </div>
      </div>
      <p className="text-sm text-muted">
        {workflow.active_version === null
          ? 'Turn the workflow on to receive requests.'
          : 'Anyone with this URL can start the workflow, so keep it private.'}
      </p>
      {confirming && (
        <Confirm
          title="Replace the webhook URL?"
          action="Replace URL"
          pending={change.isPending}
          error={change.error}
          onClose={() => setConfirming(false)}
          onConfirm={() => change.mutate('webhook-token', { onSuccess: () => setConfirming(false) })}
        >
          The current URL stops working immediately. You will need to update every service that uses it.
        </Confirm>
      )}
    </section>
  )
}
