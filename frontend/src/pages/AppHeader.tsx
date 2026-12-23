import { NavLink } from 'react-router'
import { useLogout, type User } from '../api/auth'
import { Logo } from '../Knot'
import { Alert, Button } from '../ui'

export function AppHeader({ user }: { user: User }) {
  const logout = useLogout()
  const tab = ({ isActive }: { isActive: boolean }) =>
    `rounded-md px-3 py-1.5 text-sm font-semibold ${isActive ? 'bg-white' : 'text-muted hover:text-ink'}`
  return (
    <header className="flex flex-wrap items-center gap-x-6 gap-y-3 border-b border-line bg-white px-6 py-3">
      <Logo />
      <nav className="flex rounded-lg bg-mist p-1">
        <NavLink end to="/" className={tab}>Workflows</NavLink>
        <NavLink to="/credentials" className={tab}>Credentials</NavLink>
      </nav>
      <div className="ml-auto flex items-center gap-4 text-sm">
        <Alert>{logout.error?.message}</Alert>
        <span className="hidden text-muted sm:inline">{user.email}</span>
        <Button onClick={() => logout.mutate()} disabled={logout.isPending}>Sign out</Button>
      </div>
    </header>
  )
}
