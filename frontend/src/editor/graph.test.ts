import { expect, test } from 'vitest'
import type { Definition, NodeType } from '../api/workflows'
import { createsCycle, dataNames, fromFlow, nextId, ports, toFlow, upstream } from './graph'

const definition: Definition = {
  nodes: [
    { id: 'webhook_1', type: 'webhook', name: 'Start', position: { x: 0, y: 0 }, config: {} },
    { id: 'if_1', type: 'if', name: 'Check', position: { x: 1.5, y: -2 }, config: { condition: 'true' } },
    { id: 'http_1', type: 'http', name: 'Send', position: { x: 9, y: 9 }, config: { body: { a: [1, null] } }, max_attempts: 3 },
  ],
  edges: [
    { id: 'a', source: 'webhook_1', source_port: 'main', target: 'if_1' },
    { id: 'b', source: 'if_1', source_port: 'false', target: 'http_1' },
  ],
}

test('a definition survives the round trip through React Flow', () => {
  const { nodes, edges } = toFlow(definition)
  expect(fromFlow(nodes, edges)).toEqual(definition)
})

test('moving a node changes the saved position', () => {
  const { nodes, edges } = toFlow(definition)
  nodes[0] = { ...nodes[0], position: { x: 5, y: 6 } }
  expect(fromFlow(nodes, edges).nodes[0].position).toEqual({ x: 5, y: 6 })
})

test('execution results decide how edges look', () => {
  const result = { attempt: 1, input: null, output: null, error: null, started_at: '', finished_at: null }
  const { edges } = toFlow(definition, [
    { ...result, node_id: 'webhook_1', status: 'succeeded', port: 'main' },
    { ...result, node_id: 'if_1', status: 'succeeded', port: 'true' },
  ])
  expect(edges.map((e) => e.data?.state)).toEqual(['taken', 'idle'])
})

test('cycles are detected at any distance', () => {
  expect(createsCycle(definition.edges, { source: 'http_1', target: 'webhook_1' })).toBe(true)
  expect(createsCycle(definition.edges, { source: 'if_1', target: 'if_1' })).toBe(true)
  expect(createsCycle(definition.edges, { source: 'webhook_1', target: 'http_1' })).toBe(false)
})

test('upstream lists every earlier node once, nearest first', () => {
  const edges = [...definition.edges, { source: 'webhook_1', target: 'http_1' }]
  expect(upstream(edges, 'http_1')).toEqual(['if_1', 'webhook_1'])
})

test('nextId fills the first gap', () => {
  expect(nextId('http', ['http_1', 'http_3'])).toBe('http_2')
})

test('switch outputs show their value and hide when empty and unused', () => {
  const field = (name: string) => ({ name, label: name.replace('case_', 'Case '), type: 'text' as const, required: false })
  const type = { outputs: ['case_1', 'case_2', 'case_3', 'other'], fields: ['case_1', 'case_2', 'case_3'].map(field) } as NodeType
  const step = { id: 's', type: 'switch', name: '', position: { x: 0, y: 0 }, config: { case_1: 'paid' } }
  expect(ports(step, type, ['case_3']).map((p) => p.label)).toEqual(['paid', 'Case 3', 'Other'])
})

test('steps inside a loop use its item, and later ones its count', () => {
  const loop = { id: 'loop_1', type: 'loop', name: '', position: { x: 0, y: 0 }, config: {} }
  const edge = (source: string, sourceHandle: string, target: string) => ({ id: `${source}-${target}`, source, sourceHandle, target })
  const edges = [edge('loop_1', 'item', 'a'), edge('a', 'main', 'b'), edge('loop_1', 'done', 'c')]
  expect(dataNames(loop, 'b', edges)).toEqual(['nodes.loop_1.item', 'nodes.loop_1.index'])
  expect(dataNames(loop, 'c', edges)).toEqual(['nodes.loop_1.count'])
})
