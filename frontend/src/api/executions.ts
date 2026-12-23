import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, pagePath, type Page } from './client'
import type { Definition } from './workflows'

export type ExecutionSummary = {
  id: string
  workflow_id: string
  version: number
  trigger_type: string
  status: 'queued' | 'running' | 'waiting' | 'succeeded' | 'failed' | 'cancelled'
  error: string | null
  created_at: string
  started_at: string | null
  finished_at: string | null
}
export type NodeExecution = {
  node_id: string
  status: 'running' | 'waiting' | 'succeeded' | 'failed' | 'skipped' | 'cancelled'
  attempt: number
  input: unknown
  output: unknown
  port: string | null
  error: string | null
  started_at: string
  finished_at: string | null
}
export type Execution = ExecutionSummary & {
  definition: Definition
  nodes?: NodeExecution[] // one iteration of the steps inside loops
  iteration: number
  iterations: number // 0 without loops
}

export function useExecutions(workflowId: string, status: string) {
  return useInfiniteQuery({
    queryKey: ['executions', workflowId, status],
    queryFn: ({ pageParam }) =>
      api<Page<ExecutionSummary>>('GET', pagePath(`/workflows/${workflowId}/executions`, { status, cursor: pageParam })),
    initialPageParam: null as string | null,
    getNextPageParam: (page) => page.next_cursor,
    refetchInterval: 5000,
  })
}

export function useCancelExecution() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api<Execution>('POST', `/executions/${id}/cancel`),
    // Refresh after an error too: the execution may just have finished.
    onSettled: (_data, _error, id) => {
      queryClient.invalidateQueries({ queryKey: ['executions'] })
      return queryClient.invalidateQueries({ queryKey: ['execution', id] })
    },
  })
}

export function useRepeatExecution() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api<{ execution_id: string }>('POST', `/executions/${id}/rerun`),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['executions'] }),
  })
}

/** Without an iteration, loops show the last item that was started. */
export function useExecution(id: string | undefined, iteration?: number) {
  return useQuery({
    queryKey: ['execution', id, iteration],
    queryFn: () => api<Execution>('GET', `/executions/${id}${iteration === undefined ? '' : `?iteration=${iteration}`}`),
    enabled: !!id,
    placeholderData: (previous) => (previous?.id === id ? previous : undefined),
    refetchInterval: (query) => (query.state.data?.finished_at ? false : 2000),
  })
}
