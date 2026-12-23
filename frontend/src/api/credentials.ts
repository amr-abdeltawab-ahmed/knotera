import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, type Page } from './client'
import type { Field } from './workflows'

export type CredentialType = {
  type: string
  label: string
  description: string
  fields: Field[]
  oauth?: { redirect_url: string } // set if it must be connected to an account
}
export type CredentialSummary = { id: string; name: string; type: string; connected: boolean; updated_at: string }
/** Secret values are never sent to the browser. */
export type Credential = CredentialSummary & { values: Record<string, string> }

export function useCredentialTypes() {
  return useQuery({
    queryKey: ['credential-types'],
    queryFn: () => api<{ items: CredentialType[] }>('GET', '/credential-types').then((r) => r.items),
    staleTime: Infinity,
  })
}

/** Whether a credential still has to be connected to an account before steps can use it. */
export function useNeedsConnection() {
  const types = useCredentialTypes().data
  return (credential: CredentialSummary) => !credential.connected && !!types?.find((t) => t.type === credential.type)?.oauth
}

export function useCredentials() {
  return useQuery({
    queryKey: ['credentials'],
    queryFn: () => api<Page<CredentialSummary>>('GET', '/credentials').then((r) => r.items),
  })
}

export function useCredential(id: string | undefined) {
  return useQuery({
    queryKey: ['credential', id],
    queryFn: () => api<Credential>('GET', `/credentials/${id}`),
    enabled: !!id,
    staleTime: 0,
    gcTime: 0, // the form must start from current values
  })
}

/** Creates a credential, or updates it when there is an ID. */
export function useSaveCredential(id?: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ name, type, values }: { name: string; type: string; values: Record<string, string> }) =>
      id ? api<Credential>('PATCH', `/credentials/${id}`, { name, values }) : api<Credential>('POST', '/credentials', { name, type, values }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['credentials'] }),
  })
}

export function useDeleteCredential() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => api<void>('DELETE', `/credentials/${id}`),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['credentials'] }),
  })
}
