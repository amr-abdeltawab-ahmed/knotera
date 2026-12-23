import type { Edge, Node } from '@xyflow/react'
import type { NodeExecution } from '../api/executions'
import type { Definition, NodeType, WorkflowNode } from '../api/workflows'

export type StepNode = Node<{ step: WorkflowNode; result?: NodeExecution }, 'step'>
export type CordEdge = Edge<{ state?: 'taken' | 'running' | 'idle' }, 'cord'>

type Link = { source: string; target: string }

/** The text under a step's name. */
export function summarize(step: WorkflowNode, type?: NodeType): string {
  if (!type) return step.type
  if (step.type === 'delay') {
    const { amount, unit } = step.config
    return amount ? `${amount} ${String(amount) === '1' ? String(unit).replace(/s$/, '') : unit}` : 'Wait for is not set'
  }
  const field = type.fields.find((f) => f.type === 'text' || f.type === 'expression')
  return field ? String(step.config[field.name] || `${field.label} is not set`) : type.description
}

/**
 * The outputs to draw. One that is named like a field, as in Switch, is
 * labelled with the field's value and hidden while that is empty and unused.
 */
export function ports(step: WorkflowNode, type: NodeType | undefined, used: string[]): { id: string; label: string }[] {
  return (type?.outputs ?? ['main']).flatMap((id) => {
    const field = type?.fields.find((f) => f.name === id)
    const value = field && String(step.config[id] ?? '').trim()
    if (field && !value && !used.includes(id)) return []
    return { id, label: value || field?.label || id[0].toUpperCase() + id.slice(1) }
  })
}

/** Converts a saved definition to React Flow, with results when showing an execution. */
export function toFlow(def: Definition, results?: NodeExecution[]): { nodes: StepNode[]; edges: CordEdge[] } {
  const byId = new Map(results?.map((r) => [r.node_id, r]))
  return {
    nodes: def.nodes.map((step) => ({
      id: step.id,
      type: 'step',
      position: step.position,
      data: { step, result: byId.get(step.id) },
    })),
    edges: def.edges.map((edge) => {
      const source = byId.get(edge.source)
      // A loop starts its item output while it is still running.
      const taken = edge.source_port === 'item' ? byId.has(edge.target) : source?.status === 'succeeded' && source.port === edge.source_port
      const running = taken && byId.get(edge.target)?.status === 'running'
      return {
        id: edge.id,
        type: 'cord',
        source: edge.source,
        sourceHandle: edge.source_port,
        target: edge.target,
        data: { state: results ? (running ? 'running' : taken ? 'taken' : 'idle') : undefined },
      }
    }),
  }
}

export function fromFlow(nodes: StepNode[], edges: CordEdge[]): Definition {
  return {
    nodes: nodes.map((node) => ({ ...node.data.step, position: node.position })),
    edges: edges.map((edge) => ({
      id: edge.id,
      source: edge.source,
      source_port: edge.sourceHandle ?? 'main',
      target: edge.target,
    })),
  }
}

/** Every node that runs before `id`, nearest first. */
export function upstream(edges: Link[], id: string): string[] {
  const found: string[] = []
  const queue = [id]
  for (const current of queue) {
    for (const edge of edges) {
      if (edge.target === current && edge.source !== id && !found.includes(edge.source)) {
        found.push(edge.source)
        queue.push(edge.source)
      }
    }
  }
  return found
}

/** What an expression can use from step `source` in step `id`, which comes after it. */
export function dataNames(source: WorkflowNode, id: string, edges: CordEdge[]): string[] {
  if (source.type !== 'loop') return triggerData[source.type] ?? [`nodes.${source.id}`]
  const withoutItem = edges.filter((e) => !(e.source === source.id && e.sourceHandle === 'item'))
  const inside = !upstream(withoutItem, id).includes(source.id)
  return (inside ? ['item', 'index'] : ['count']).map((name) => `nodes.${source.id}.${name}`)
}

const triggerData: Record<string, string[]> = {
  webhook: ['trigger.body', 'trigger.query', 'trigger.headers'],
  manual: ['trigger.body'],
  schedule: ['trigger.scheduled_at'],
}

export function createsCycle(edges: Link[], link: Link): boolean {
  return link.source === link.target || upstream(edges, link.source).includes(link.target)
}

/** The first free ID such as "http_2". */
export function nextId(type: string, taken: string[]): string {
  let n = 1
  while (taken.includes(`${type}_${n}`)) n++
  return `${type}_${n}`
}
