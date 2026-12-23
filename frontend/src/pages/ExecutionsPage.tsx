import { Background, Controls, ReactFlow, ReactFlowProvider, useNodesState } from '@xyflow/react'
import { useEffect, useMemo, useState } from 'react'
import { NavLink, useNavigate, useParams } from 'react-router'
import { useCancelExecution, useExecution, useExecutions, useRepeatExecution, type Execution, type NodeExecution } from '../api/executions'
import { useWorkflow } from '../api/workflows'
import { edgeTypes, fitOptions, nodeTypes } from '../editor/canvas'
import { toFlow, type StepNode } from '../editor/graph'
import { Alert, Button, CopyButton, Status, formatDuration, formatTime, inputClass } from '../ui'
import { WorkflowHeader } from './WorkflowHeader'

export function ExecutionsPage() {
  const { id = '', executionId } = useParams()
  const [status, setStatus] = useState('')
  const workflow = useWorkflow(id)
  const list = useExecutions(id, status)
  const executions = list.data?.pages.flatMap((p) => p.items) ?? []
  const shown = executionId ?? executions[0]?.id
  const [chosen, setChosen] = useState<{ id?: string; iteration: number }>()
  const execution = useExecution(shown, chosen?.id === shown ? chosen?.iteration : undefined)
  // The open execution refreshes more often than the list.
  const latest = executions.map((e) => (e.id === execution.data?.id ? execution.data : e))

  if (workflow.error) return <main className="p-6"><Alert>{workflow.error.message}</Alert></main>
  if (!workflow.data) return null
  return (
    <div className="flex h-full flex-col">
      <WorkflowHeader workflow={workflow.data} />
      <div className="flex min-h-0 flex-1 flex-col sm:flex-row">
        <aside aria-label="Executions" className="flex max-h-60 shrink-0 flex-col border-b border-line bg-white sm:max-h-none sm:w-72 sm:border-r sm:border-b-0">
          <label className="border-b border-line p-4 text-sm font-semibold">
            Show
            <select className={`${inputClass} mt-1 font-normal`} value={status} onChange={(e) => setStatus(e.target.value)}>
              <option value="">All executions</option>
              <option value="succeeded">Succeeded</option>
              <option value="failed">Failed</option>
              <option value="running">Running</option>
              <option value="waiting">Waiting</option>
              <option value="queued">Queued</option>
              <option value="cancelled">Cancelled</option>
            </select>
          </label>
          <ul className="min-h-0 flex-1 overflow-y-auto p-2">
            {latest.map((e) => (
              <li key={e.id}>
                <NavLink
                  to={`/workflows/${id}/executions/${e.id}`}
                  aria-current={e.id === shown ? 'page' : undefined}
                  className={`block rounded-lg px-3 py-2 ${e.id === shown ? 'bg-mist' : 'hover:bg-mist/60'}`}
                >
                  <span className="flex justify-between gap-2">
                    <Status status={e.status} />
                    {e.started_at && e.finished_at && <span className="text-sm text-muted tabular-nums">{formatDuration(e.started_at, e.finished_at)}</span>}
                  </span>
                  <time className="text-sm text-muted" dateTime={e.created_at}>{formatTime(e.created_at)}</time>
                </NavLink>
              </li>
            ))}
            {list.hasNextPage && (
              <li className="p-2"><Button className="w-full" onClick={() => list.fetchNextPage()} disabled={list.isFetchingNextPage}>Show older</Button></li>
            )}
          </ul>
          {list.error && <div className="p-2"><Alert>{list.error.message}</Alert></div>}
        </aside>

        {execution.error ? (
          <div className="p-6"><Alert>{execution.error.message}</Alert></div>
        ) : execution.data ? (
          <ReactFlowProvider key={execution.data.id}>
            <ExecutionView execution={execution.data} onIteration={(iteration) => setChosen({ id: shown, iteration })} />
          </ReactFlowProvider>
        ) : list.isSuccess && !shown ? (
          <main className="grid flex-1 place-items-center p-6 text-center">
            <div>
              <h2 className="text-2xl font-bold tracking-tight">{status ? 'Nothing matches this filter' : 'No executions yet'}</h2>
              <p className="mt-1 max-w-sm text-muted">
                {status
                  ? 'Choose another status to see more.'
                  : 'Select Run in the editor, or turn the workflow on and wait for its trigger.'}
              </p>
            </div>
          </main>
        ) : null}
      </div>
    </div>
  )
}

const startedBy: Record<string, string> = {
  webhook: 'Started by a webhook',
  schedule: 'Started by its schedule',
  manual: 'Started by hand',
}

function ExecutionView({ execution, onIteration }: { execution: Execution; onIteration: (iteration: number) => void }) {
  const cancel = useCancelExecution()
  const repeat = useRepeatExecution()
  const navigate = useNavigate()
  const flow = useMemo(() => toFlow(execution.definition, execution.nodes), [execution])
  const [nodes, setNodes, onNodesChange] = useNodesState<StepNode>(flow.nodes)
  useEffect(() => {
    // Update results while keeping React Flow's measurements and the selection.
    setNodes((current) => current.map((node, i) => ({ ...node, data: flow.nodes[i].data })))
  }, [flow, setNodes])
  const selected = nodes.find((n) => n.selected)

  return (
    <>
      <main className="flex min-h-0 min-w-0 flex-1 flex-col">
        <div className="space-y-2 border-b border-line bg-white px-4 py-3">
          <div className="flex flex-wrap items-center gap-x-5 gap-y-1 text-sm">
            <Status status={execution.status} />
            <span>Version {execution.version}</span>
            <span>{startedBy[execution.trigger_type]}</span>
            {execution.iterations > 0 && (
              <label className="flex items-center gap-2 whitespace-nowrap">
                Loop item
                <input
                  className={`${inputClass} max-w-20`}
                  type="number"
                  min={1}
                  max={execution.iterations}
                  value={execution.iteration + 1}
                  onChange={(e) => {
                    const item = e.target.valueAsNumber
                    if (item >= 1 && item <= execution.iterations) onIteration(item - 1)
                  }}
                />
                of {execution.iterations}
              </label>
            )}
            <span className="ml-auto flex gap-2">
              {!execution.finished_at && <Button onClick={() => cancel.mutate(execution.id)} disabled={cancel.isPending}>Cancel</Button>}
              <Button
                title={`Uses version ${execution.version} and the same trigger data`}
                disabled={repeat.isPending}
                onClick={() =>
                  repeat.mutate(execution.id, {
                    onSuccess: ({ execution_id }) => navigate(`/workflows/${execution.workflow_id}/executions/${execution_id}`),
                  })
                }
              >
                Run again
              </Button>
            </span>
          </div>
          <Alert>{execution.error ?? cancel.error?.message ?? repeat.error?.message}</Alert>
        </div>
        <div className="min-h-60 flex-1">
          <ReactFlow
            nodes={nodes}
            edges={flow.edges}
            onNodesChange={onNodesChange}
            nodeTypes={nodeTypes}
            edgeTypes={edgeTypes}
            nodesDraggable={false}
            nodesConnectable={false}
            edgesFocusable={false}
            deleteKeyCode={null}
            minZoom={0.2}
            fitView
            fitViewOptions={fitOptions}
          >
            <Background gap={24} size={2} />
            <Controls showInteractive={false} />
          </ReactFlow>
        </div>
      </main>
      <aside aria-label="Step result" className="max-h-1/2 shrink-0 overflow-y-auto border-t border-line bg-white p-5 sm:max-h-none sm:w-96 sm:border-t-0 sm:border-l">
        {selected ? (
          <Result name={selected.data.step.name || selected.id} result={selected.data.result} />
        ) : (
          <p className="text-sm text-muted">Select a step to see what went in and what came out.</p>
        )}
      </aside>
    </>
  )
}

function Result({ name, result }: { name: string; result?: NodeExecution }) {
  return (
    <div className="space-y-5">
      <h2 className="text-lg font-bold tracking-tight">{name}</h2>
      {!result ? (
        <p className="text-sm text-muted">This step has not run.</p>
      ) : (
        <>
          <p className="flex flex-wrap gap-x-5 gap-y-1 text-sm">
            <Status status={result.status} />
            {result.finished_at && result.status !== 'skipped' && <span>{formatDuration(result.started_at, result.finished_at)}</span>}
            {result.attempt > 1 && <span>{result.attempt} attempts</span>}
          </p>
          <Alert>{result.error}</Alert>
          {result.status === 'cancelled' && <p className="text-sm text-muted">Cancelled while this step was active. Its action may or may not have happened.</p>}
          {result.status === 'skipped' && <p className="text-sm text-muted">The workflow took another path.</p>}
          <Json title="Input" value={result.input} />
          <Json title="Output" value={result.output} />
        </>
      )}
    </div>
  )
}

function Json({ title, value }: { title: string; value: unknown }) {
  if (value === null || value === undefined) return null
  const text = JSON.stringify(value, null, 2)
  return (
    <section>
      <div className="mb-1 flex items-center justify-between">
        <h3 className="text-sm font-semibold">{title}</h3>
        <CopyButton text={text}>Copy</CopyButton>
      </div>
      <pre className="max-h-96 overflow-auto rounded-lg bg-mist p-3 text-xs leading-relaxed">{text}</pre>
    </section>
  )
}
