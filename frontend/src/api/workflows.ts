import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, pagePath, type Page } from './client'

export type WorkflowNode = {
  id: string
  type: string
  name: string
  position: { x: number; y: number }
  config: Record<string, unknown>
  timeout_seconds?: number
  max_attempts?: number
}
export type WorkflowEdge = { id: string; source: string; source_port: string; target: string }
export type Definition = { nodes: WorkflowNode[]; edges: WorkflowEdge[] }

export type WorkflowSummary = {
  id: string
  name: string
  active_version: number | null
  latest_version: number
  webhook_url: string
  next_run_at: string | null
  created_at: string
  updated_at: string
}
export type Workflow = WorkflowSummary & { definition: Definition }

export type Field = {
  name: string
  label: string
  type: 'text' | 'textarea' | 'expression' | 'select' | 'json' | 'credential' | 'timezone' | 'secret'
  help?: string
  options?: string[]
  default?: string
  credentials?: string[]
  required: boolean
}
export type NodeType = {
  type: string
  label: string
  description: string
  icon: string
  kind: 'trigger' | 'logic' | 'action'
  outputs: string[]
  fields: Field[]
  pure: boolean
}

export function useNodeTypes() {
  return useQuery({
    queryKey: ['node-types'],
    queryFn: () => api<{ items: NodeType[] }>('GET', '/node-types').then((r) => r.items),
    staleTime: Infinity,
  })
}

export function useWorkflows() {
  return useInfiniteQuery({
    queryKey: ['workflows'],
    queryFn: ({ pageParam }) => api<Page<WorkflowSummary>>('GET', pagePath('/workflows', { cursor: pageParam })),
    initialPageParam: null as string | null,
    getNextPageParam: (page) => page.next_cursor,
  })
}

export function useWorkflow(id: string) {
  return useQuery({ queryKey: ['workflow', id], queryFn: () => api<Workflow>('GET', `/workflows/${id}`) })
}

export function useCreateWorkflow() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (name: string) => api<Workflow>('POST', '/workflows', { name }),
    onSuccess: (workflow) => {
      queryClient.setQueryData(['workflow', workflow.id], workflow)
      return queryClient.invalidateQueries({ queryKey: ['workflows'] })
    },
  })
}

export function useDeleteWorkflow() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api<void>('DELETE', `/workflows/${id}`),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['workflows'] }),
  })
}

/** Changes to a workflow that return its new state. */
export function useChangeWorkflow(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (change: { rename: string } | { activate: number } | 'deactivate' | 'webhook-token') => {
      if (change === 'deactivate' || change === 'webhook-token') return api<Workflow>('POST', `/workflows/${id}/${change}`)
      if ('rename' in change) return api<Workflow>('PATCH', `/workflows/${id}`, { name: change.rename })
      return api<Workflow>('POST', `/workflows/${id}/activate`, { version: change.activate })
    },
    onSuccess: (workflow) => {
      queryClient.setQueryData(['workflow', id], workflow)
      queryClient.invalidateQueries({ queryKey: ['workflows'] })
    },
  })
}

export function useSaveVersion(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: { base_version: number; definition: Definition }) =>
      api<{ version: number; definition: Definition }>('POST', `/workflows/${id}/versions`, input),
    onSuccess: ({ version, definition }) => {
      queryClient.setQueryData<Workflow>(['workflow', id], (w) => w && { ...w, latest_version: version, definition })
      queryClient.invalidateQueries({ queryKey: ['workflows'] })
    },
  })
}
