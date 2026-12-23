import type { ReactNode } from 'react'
import { Link, NavLink } from 'react-router'
import type { Workflow } from '../api/workflows'
import { Knot } from '../Knot'

export function WorkflowHeader({ workflow, title, children }: { workflow: Workflow; title?: ReactNode; children?: ReactNode }) {
  const tab = ({ isActive }: { isActive: boolean }) =>
    `rounded-md px-3 py-1.5 text-sm font-semibold ${isActive ? 'bg-white' : 'text-muted hover:text-ink'}`
  return (
    <header className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-line bg-white px-4 py-2.5">
      <Link to="/" aria-label="All workflows" className="rounded-lg">
        <Knot className="size-8" segments={72} cord="var(--color-petrol)" gap="white" />
      </Link>
      {title ?? <h1 className="truncate font-bold">{workflow.name}</h1>}
      <nav className="flex rounded-lg bg-mist p-1">
        <NavLink end to={`/workflows/${workflow.id}`} className={tab}>Build</NavLink>
        <NavLink to={`/workflows/${workflow.id}/executions`} className={tab}>History</NavLink>
      </nav>
      <div className="ml-auto flex flex-wrap items-center gap-2">{children}</div>
    </header>
  )
}
