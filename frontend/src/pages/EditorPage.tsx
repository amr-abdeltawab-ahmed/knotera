import { Background, Controls, ReactFlow, ReactFlowProvider, useReactFlow, type Connection } from '@xyflow/react'
import { useEffect, useEffectEvent, useRef, useState, type DragEvent } from 'react'
import { useBlocker, useParams } from 'react-router'
import { api, ApiError } from '../api/client'
import { useChangeWorkflow, useNodeTypes, useSaveVersion, useWorkflow, type NodeType, type Workflow } from '../api/workflows'
import { edgeTypes, fitOptions, nodeTypes } from '../editor/canvas'
import { createsCycle, fromFlow, type CordEdge } from '../editor/graph'
import { StepIcon } from '../editor/StepIcon'
import { StepPanel } from '../editor/StepPanel'
import { useDirty, useEditor } from '../editor/store'
import { Alert, Button, Confirm } from '../ui'
import { RunButton } from './RunButton'
import { WorkflowHeader } from './WorkflowHeader'

export function EditorPage() {
  const { id = '' } = useParams()
  const workflow = useWorkflow(id)
  const types = useNodeTypes()
  const error = workflow.error ?? types.error
  if (error && !workflow.data) return <main className="p-6"><Alert>{error.message}</Alert></main>
  if (!workflow.data || !types.data) return null
  return (
    <ReactFlowProvider key={id}>
      <Editor workflow={workflow.data} types={types.data} />
    </ReactFlowProvider>
  )
}

function Editor({ workflow, types }: { workflow: Workflow; types: NodeType[] }) {
  const loaded = useEditor((s) => s.workflowId === workflow.id)
  const dirty = useDirty()
  const baseVersion = useEditor((s) => s.baseVersion)

  // Load once, and again only if there is a newer version and nothing to lose.
  useEffect(() => {
    if (!loaded || (!dirty && workflow.latest_version > baseVersion)) useEditor.getState().load(workflow)
  }, [loaded, dirty, baseVersion, workflow])
  useEffect(() => () => useEditor.getState().close(), [])

  const blocker = useBlocker(dirty)
  useEffect(() => {
    if (!dirty) return
    const warn = (event: BeforeUnloadEvent) => event.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty])

  const selected = useEditor((s) => s.nodes.find((n) => n.selected))
  return (
    <div className="flex h-full flex-col">
      <Toolbar workflow={workflow} types={types} />
      <div className="relative flex min-h-0 flex-1 flex-col sm:flex-row">
        <Palette types={types} />
        {loaded && <Canvas types={types} />}
        {selected && (
          <StepPanel key={selected.id} node={selected} type={types.find((t) => t.type === selected.data.step.type)} workflow={workflow} />
        )}
      </div>
      {blocker.state === 'blocked' && (
        <Confirm title="Leave without saving?" action="Discard changes" onClose={blocker.reset} onConfirm={blocker.proceed}>
          Your latest changes to this workflow have not been saved.
        </Confirm>
      )}
    </div>
  )
}

function Toolbar({ workflow, types }: { workflow: Workflow; types: NodeType[] }) {
  const dirty = useDirty()
  const problems = useEditor((s) => s.problems)
  const select = useEditor((s) => s.select)
  const nodes = useEditor((s) => s.nodes)
  const saveVersion = useSaveVersion(workflow.id)
  const change = useChangeWorkflow(workflow.id)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<ApiError | null>(null)

  const active = workflow.active_version !== null
  const trigger = nodes.find((n) => types.find((t) => t.type === n.data.step.type)?.kind === 'trigger')?.data.step.type
  const manual = trigger === 'manual'
  const unpublished = active && (dirty || workflow.active_version !== workflow.latest_version)

  async function save(overwrite = false) {
    const { nodes, edges, revision, baseVersion, saved } = useEditor.getState()
    const base = overwrite ? (await api<Workflow>('GET', `/workflows/${workflow.id}`)).latest_version : baseVersion
    const { version } = await saveVersion.mutateAsync({ base_version: base, definition: fromFlow(nodes, edges) })
    saved(revision, version)
  }

  async function saveIfDirty() {
    const { revision, savedRevision } = useEditor.getState()
    if (revision !== savedRevision) await save()
  }

  async function publish() {
    await saveIfDirty()
    await change.mutateAsync({ activate: useEditor.getState().baseVersion })
  }

  /** Runs an action and shows its errors. Returns whether it succeeded. */
  async function run(action: () => Promise<unknown>) {
    if (busy) return false
    setBusy(true)
    setError(null)
    useEditor.setState({ problems: [] })
    try {
      await action()
      return true
    } catch (err) {
      const failure = err instanceof ApiError ? err : new ApiError(0, String(err))
      if (failure.details.length) useEditor.setState({ problems: failure.details })
      else setError(failure)
      return false
    } finally {
      setBusy(false)
    }
  }

  const saveShortcut = useEffectEvent((event: KeyboardEvent) => {
    if ((event.ctrlKey || event.metaKey) && event.key === 's') {
      event.preventDefault()
      if (dirty) run(() => save())
    }
  })
  useEffect(() => {
    const listener = (event: KeyboardEvent) => saveShortcut(event)
    window.addEventListener('keydown', listener)
    return () => window.removeEventListener('keydown', listener)
  }, [])

  return (
    <>
      <WorkflowHeader workflow={workflow} title={<Title workflow={workflow} />}>
        <p className="text-sm text-muted" role="status">
          {busy ? 'Saving' : dirty ? 'Unsaved changes' : !active ? (manual ? 'Saved' : 'Off') : unpublished ? `Version ${workflow.active_version} is live, newer changes are not` : 'On and up to date'}
        </p>
        <Button onClick={() => run(() => save())} disabled={busy || !dirty}>Save</Button>
        {active && <Button onClick={() => run(() => change.mutateAsync('deactivate'))} disabled={busy}>Turn off</Button>}
        {trigger && (
          <RunButton
            workflowId={workflow.id}
            acceptsData={trigger !== 'schedule'}
            primary={manual}
            disabled={busy}
            onRun={(start) => run(async () => { await saveIfDirty(); await start() })}
          />
        )}
        {!manual && (!active || unpublished) && (
          <Button look="primary" onClick={() => run(publish)} disabled={busy}>{active ? 'Publish changes' : 'Turn on'}</Button>
        )}
      </WorkflowHeader>

      {error && (
        <div className="border-b border-line bg-white px-4 py-2">
          <Alert>
            <span className="flex flex-wrap items-center gap-3">
              {error.status === 409 ? 'Someone saved this workflow after you opened it. Your changes are still here.' : error.message}
              {error.status === 409 && <Button onClick={() => run(() => save(true))}>Save mine as the newest version</Button>}
            </span>
          </Alert>
        </div>
      )}
      {problems.length > 0 && (
        <div className="max-h-40 overflow-y-auto border-b border-line bg-white px-4 py-2">
          <Alert>
            <p className="font-semibold">Fix these first:</p>
            <ul className="mt-1 space-y-1">
              {problems.map((p, i) => {
                const step = nodes.find((n) => n.id === p.node_id)?.data.step
                const field = types.find((t) => t.type === step?.type)?.fields.find((f) => f.name === p.field)?.label ?? p.field
                const text = [field, p.message].filter(Boolean).join(' ')
                return (
                  <li key={i}>
                    {step ? <button className="text-left underline underline-offset-2" onClick={() => select(step.id)}>{step.name || step.id}: {text}</button> : text}
                  </li>
                )
              })}
            </ul>
          </Alert>
        </div>
      )}
    </>
  )
}

function Title({ workflow }: { workflow: Workflow }) {
  const { mutate } = useChangeWorkflow(workflow.id)
  const [name, setName] = useState(workflow.name)
  return (
    <input
      aria-label="Workflow name"
      className="field-sizing-content max-w-64 min-w-24 rounded-md border border-transparent px-2 py-1 font-bold hover:border-line"
      value={name}
      maxLength={100}
      onChange={(e) => setName(e.target.value)}
      onKeyDown={(e) => e.key === 'Enter' && e.currentTarget.blur()}
      onBlur={() => {
        if (!name.trim()) setName(workflow.name)
        else if (name.trim() !== workflow.name) mutate({ rename: name }, { onError: () => setName(workflow.name) })
      }}
    />
  )
}

const kinds = [
  { kind: 'trigger', title: 'Start with' },
  { kind: 'logic', title: 'Decide' },
  { kind: 'action', title: 'Do' },
] as const

const moveDuration = () => (matchMedia('(prefers-reduced-motion: reduce)').matches ? 0 : 200)
const dragType = 'application/x-knotera-step'

function Palette({ types }: { types: NodeType[] }) {
  const add = useEditor((s) => s.add)
  const nodes = useEditor((s) => s.nodes)
  const hasTrigger = nodes.some((n) => types.find((t) => t.type === n.data.step.type)?.kind === 'trigger')
  return (
    <aside aria-label="Steps" className="flex shrink-0 gap-6 overflow-auto border-b border-line bg-white p-4 sm:w-60 sm:flex-col sm:border-r sm:border-b-0">
      {kinds.map(({ kind, title }) => (
        <section key={kind} className="shrink-0">
          <h2 className="mb-2 text-sm font-semibold text-muted">{title}</h2>
          <div className="flex gap-2 sm:flex-col">
            {types.filter((t) => t.kind === kind).map((type) => {
              const disabled = kind === 'trigger' && hasTrigger
              return (
                <button
                  key={type.type}
                  type="button"
                  disabled={disabled}
                  title={disabled ? 'A workflow has one trigger' : type.description}
                  draggable={!disabled}
                  onDragStart={(e) => {
                    e.dataTransfer.setData(dragType, type.type)
                    e.dataTransfer.effectAllowed = 'copy'
                  }}
                  onClick={() => add(type, types)}
                  className="flex items-center gap-3 rounded-lg p-1.5 text-left font-semibold whitespace-nowrap hover:bg-mist disabled:opacity-45 sm:w-full"
                >
                  <StepIcon type={type} />
                  {type.label}
                </button>
              )
            })}
          </div>
        </section>
      ))}
    </aside>
  )
}

function Canvas({ types }: { types: NodeType[] }) {
  const { nodes, edges, changeNodes, changeEdges, connect, add } = useEditor()
  const { screenToFlowPosition, fitView, getViewport, setViewport } = useReactFlow()
  const canvas = useRef<HTMLElement>(null)

  // Bring steps that were added by clicking into view.
  const count = nodes.length
  useEffect(() => {
    fitView({ ...fitOptions, duration: moveDuration() })
  }, [count, fitView])

  // Opening the settings narrows the canvas, so move the selected step out from under them.
  const selectedId = nodes.find((n) => n.selected)?.id
  useEffect(() => {
    const node = useEditor.getState().nodes.find((n) => n.id === selectedId)
    if (!node || !canvas.current) return
    const view = getViewport()
    const right = (node.position.x + (node.measured?.width ?? 240)) * view.zoom + view.x + 24
    const hidden = right - canvas.current.clientWidth
    if (hidden > 0) setViewport({ ...view, x: view.x - hidden }, { duration: moveDuration() })
  }, [selectedId, getViewport, setViewport])

  function drop(event: DragEvent) {
    const type = types.find((t) => t.type === event.dataTransfer.getData(dragType))
    if (!type) return
    event.preventDefault()
    const { x, y } = screenToFlowPosition({ x: event.clientX, y: event.clientY })
    add(type, types, { x: Math.round(x - 120), y: Math.round(y - 30) })
  }

  return (
    <main ref={canvas} className="relative min-h-0 min-w-0 flex-1" aria-label="Workflow">
      <ReactFlow
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        edgeTypes={edgeTypes}
        onNodesChange={changeNodes}
        onEdgesChange={changeEdges}
        onConnect={connect}
        isValidConnection={(link: Connection | CordEdge) => !createsCycle(edges, link)}
        onDragOver={(e) => e.preventDefault()}
        onDrop={drop}
        deleteKeyCode={['Backspace', 'Delete']}
        connectionRadius={40}
        minZoom={0.2}
        fitView
        fitViewOptions={fitOptions}
      >
        <Background gap={24} size={2} />
        <Controls showInteractive={false} />
      </ReactFlow>
      {!nodes.length && (
        <div className="pointer-events-none absolute inset-0 grid place-items-center p-6 text-center">
          <div>
            <h2 className="text-2xl font-bold tracking-tight">Start with a trigger</h2>
            <p className="mt-1 max-w-xs text-muted">It decides when the workflow runs. Select one, or drag it here.</p>
          </div>
        </div>
      )}
    </main>
  )
}
