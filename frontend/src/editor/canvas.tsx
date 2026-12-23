import { BaseEdge, EdgeToolbar, Handle, Position, getBezierPath, useNodeConnections, useReactFlow, useUpdateNodeInternals, type EdgeProps, type NodeProps } from '@xyflow/react'
import { useEffect, useRef } from 'react'
import { useNodeTypes } from '../api/workflows'
import { Status } from '../ui'
import { ports, summarize, type CordEdge, type StepNode } from './graph'
import { StepIcon } from './StepIcon'
import { useEditor } from './store'

function Step({ id, data: { step, result }, selected, isConnectable }: NodeProps<StepNode>) {
  const type = useNodeTypes().data?.find((t) => t.type === step.type)
  const hasProblem = useEditor((s) => s.problems.some((p) => p.node_id === id))
  const used = useNodeConnections({ handleType: 'source' }).map((c) => c.sourceHandle ?? 'main')
  const outputs = ports(step, type, used)
  const shown = outputs.map((p) => p.id).join()
  const updateNodeInternals = useUpdateNodeInternals()
  const measured = useRef(shown)
  useEffect(() => {
    // Cords must follow moved outputs. Not on mount: that would fit the view to the first step only.
    if (measured.current !== shown) updateNodeInternals(id)
    measured.current = shown
  }, [id, shown, updateNodeInternals])

  const border = selected ? 'border-marigold' : hasProblem || result?.status === 'failed' ? 'border-bad' : 'border-line'
  return (
    <div
      className={`w-60 border-2 bg-white ${border} ${type?.kind === 'trigger' ? 'rounded-l-[2.25rem] rounded-r-xl' : 'rounded-xl'} ${result?.status === 'skipped' ? 'border-dashed opacity-70' : ''}`}
    >
      <div className="relative flex items-center gap-3 p-3">
        {type?.kind !== 'trigger' && <Handle type="target" position={Position.Left} isConnectable={isConnectable} />}
        <StepIcon type={type} />
        <div className="min-w-0">
          <p className="truncate font-bold leading-tight">{step.name || step.id}</p>
          <p className="truncate text-sm text-muted">{summarize(step, type)}</p>
        </div>
        {type?.outputs.length === 1 && <Handle type="source" id={outputs[0].id} position={Position.Right} isConnectable={isConnectable} />}
      </div>
      {type && type.outputs.length > 1 && (
        <div className="border-t border-line py-1">
          {outputs.map((port) => (
            <div key={port.id} className="relative py-1 pr-5 pl-3 text-right text-sm font-semibold">
              <span className="block truncate">{port.label}</span>
              <Handle type="source" id={port.id} position={Position.Right} isConnectable={isConnectable} />
            </div>
          ))}
        </div>
      )}
      {(result || hasProblem) && (
        <div className="border-t border-line px-3 py-1.5">
          {result ? <Status status={result.status} /> : <span className="text-sm font-semibold text-bad">Needs attention</span>}
        </div>
      )}
    </div>
  )
}

function Cord({ id, selected, data, ...props }: EdgeProps<CordEdge>) {
  const [path, x, y] = getBezierPath(props)
  const { deleteElements } = useReactFlow()
  if (data?.state === 'idle') return <BaseEdge path={path} className="cord-idle" />
  return (
    <>
      <BaseEdge path={path} className="cord" interactionWidth={24} />
      <path d={path} className={`cord-strand ${data?.state === 'running' ? 'cord-running' : ''}`} />
      {!data?.state && (
        <EdgeToolbar edgeId={id} x={x} y={y} isVisible={!!selected}>
          <button
            className="rounded-lg bg-ink px-2.5 py-1 text-sm font-semibold text-white"
            onClick={() => deleteElements({ edges: [{ id }] })}
          >
            Disconnect
          </button>
        </EdgeToolbar>
      )}
    </>
  )
}

export const fitOptions = { maxZoom: 1, padding: '10%' } as const
export const nodeTypes = { step: Step }
export const edgeTypes = { cord: Cord }
