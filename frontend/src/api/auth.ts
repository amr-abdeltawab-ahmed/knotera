import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, ApiError } from './client'

export type User = { id: string; email: string; created_at: string }

/** The signed-in user, or null when there is no valid session. */
export function useUser() {
  return useQuery({
    queryKey: ['me'],
    staleTime: Infinity, // a refetch must not close an editor with unsaved work
    queryFn: () =>
      api<User>('GET', '/auth/me').catch((err) => {
        if (err instanceof ApiError && err.status === 401) return null
        throw err
      }),
  })
}

export function useSignIn(action: 'login' | 'register') {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: { email: string; password: string }) => api<User>('POST', `/auth/${action}`, input),
    onSuccess: (user) => queryClient.setQueryData(['me'], user),
  })
}

export function useLogout() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => api<void>('POST', '/auth/logout'),
    onSuccess: () => {
      queryClient.setQueryData(['me'], null)
      // Drop the previous user's data, but keep the mounted ['me'] query.
      queryClient.removeQueries({ predicate: (query) => query.queryKey[0] !== 'me' })
    },
  })
}
