import type { ReactNode } from 'react'
import { buttonClass } from '../ui'

/** Opens the page where the user allows access to their account. A new tab keeps unsaved work in this one. */
export function ConnectLink({ id, look, children }: { id: string; look?: 'primary'; children: ReactNode }) {
  return (
    <a href={`/api/credentials/${id}/connect`} target="_blank" rel="noopener" className={buttonClass(look)}>
      {children}
    </a>
  )
}
