import type { Connection, EdgeChangeset, NodeChangeset } from '@xyflow/react'
import { create } from 'zustand'
import type { Problem } from '../api/client'
import type { NodeType, Workflow, WorkflowNode } from '../api/workflows'
import { createsCycle, nextId, toFlow, type CordEdge, type StepNode } from './graph'

type Editor = {
  workflowId: string | null
  nodes: StepNode[]
  edges: CordEdge[]
  /** The version these edits are based on. */
  baseVersion: number
  /** Counts edits, so that changes made while saving are still unsaved after it. */
  revision: number
  savedRevision: number
  problems: Problem[]

  load: (workflow: Workflow) => void
  close: () => void
  changeNodes: (changes: NodeChangeset<StepNode>) => void
  changeEdges: (changes: EdgeChangeset<CordEdge>) => void
  connect: (connection: Connection) => void
  add: (type: NodeType, types: NodeType[], position?: { x: number; y: number }) => void
  update: (id: string, change: Partial<WorkflowNode>) => void
  remove: (id: string) => void
  select: (id: string | null) => void
  saved: (revision: number, version: number) => void
}

const empty = { workflowId: null, nodes: [], edges: [], baseVersion: 0, revision: 0, savedRevision: 0, problems: [] }

export const useEditor = create<Editor>((set, get) => ({
  ...empty,
  load: (workflow) =>
    set({ ...empty, ...toFlow(workflow.definition), workflowId: workflow.id, baseVersion: workflow.latest_version }),
  close: () => set(empty),

  // React Flow also reports measurements and selection, which are not edits.
  changeNodes: (changes) =>
    set((s) => ({
      nodes: changes.applyTo(s.nodes),
      revision: changes.getByType('position').length || changes.getByType('remove').length ? s.revision + 1 : s.revision,
    })),
  changeEdges: (changes) =>
    set((s) => ({
      edges: changes.applyTo(s.edges),
      revision: changes.getByType('remove').length ? s.revision + 1 : s.revision,
    })),

  connect: ({ source, sourceHandle, target }) =>
    set((s) => {
      const port = sourceHandle ?? 'main'
      const exists = s.edges.some((e) => e.source === source && e.sourceHandle === port && e.target === target)
      if (exists || createsCycle(s.edges, { source, target })) return s
      const edge: CordEdge = { id: `${source}.${port}-${target}`, type: 'cord', source, sourceHandle: port, target }
      return { edges: [...s.edges, edge], revision: s.revision + 1 }
    }),

  // Without a position, the node goes after the selected one and is connected to it.
  add: (type, types, position) => {
    const { nodes, edges } = get()
    const id = nextId(type.type, nodes.map((n) => n.id))
    const previous = position || type.kind === 'trigger' ? undefined : (nodes.find((n) => n.selected) ?? nodes.at(-1))
    const siblings = edges.filter((e) => e.source === previous?.id).length
    const config: Record<string, unknown> = {}
    for (const field of type.fields) {
      if (field.type === 'timezone') config[field.name] = Intl.DateTimeFormat().resolvedOptions().timeZone
      else if (field.default) config[field.name] = field.default
      else if (field.type === 'select' && field.required) config[field.name] = field.options?.[0]
    }

    const step: WorkflowNode = {
      id,
      type: type.type,
      name: type.label,
      position: position ?? {
        x: previous ? previous.position.x + 340 : 0,
        y: previous ? previous.position.y + siblings * 170 : 0,
      },
      config,
    }
    set({
      nodes: [
        ...nodes.map((n) => (n.selected ? { ...n, selected: false } : n)),
        { id, type: 'step', position: step.position, data: { step }, selected: true },
      ],
      revision: get().revision + 1,
    })
    if (previous) {
      const used = edges.filter((e) => e.source === previous.id).map((e) => e.sourceHandle)
      const ports = types.find((t) => t.type === previous.data.step.type)?.outputs ?? []
      const port = ports.find((p) => !used.includes(p))
      if (port) get().connect({ source: previous.id, sourceHandle: port, target: id, targetHandle: null })
    }
  },

  update: (id, change) =>
    set((s) => ({
      nodes: s.nodes.map((n) => (n.id === id ? { ...n, data: { step: { ...n.data.step, ...change } } } : n)),
      problems: s.problems.filter((p) => p.node_id !== id),
      revision: s.revision + 1,
    })),
  remove: (id) =>
    set((s) => ({
      nodes: s.nodes.filter((n) => n.id !== id),
      edges: s.edges.filter((e) => e.source !== id && e.target !== id),
      problems: s.problems.filter((p) => p.node_id !== id),
      revision: s.revision + 1,
    })),
  select: (id) => set((s) => ({ nodes: s.nodes.map((n) => ({ ...n, selected: n.id === id })) })),
  saved: (revision, version) => set({ savedRevision: revision, baseVersion: version, problems: [] }),
}))

export const useDirty = () => useEditor((s) => s.revision !== s.savedRevision)
