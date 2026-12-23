import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter, Navigate, Route, RouterProvider, Routes } from 'react-router'
import { useUser } from './api/auth'
import { ApiError } from './api/client'
import './index.css'
import { AuthPage } from './pages/AuthPage'
import { CredentialsPage } from './pages/CredentialsPage'
import { EditorPage } from './pages/EditorPage'
import { ExecutionsPage } from './pages/ExecutionsPage'
import { WorkflowsPage } from './pages/WorkflowsPage'
import { Alert } from './ui'

function App() {
  const { data: user, isPending, error } = useUser()
  if (isPending) return null
  if (error) return <main className="p-6"><Alert>{error.message}</Alert></main>
  if (!user) {
    return (
      <Routes>
        <Route path="/register" element={<AuthPage key="register" action="register" />} />
        <Route path="/login" element={<AuthPage key="login" action="login" />} />
        <Route path="*" element={<Navigate to="/login" replace />} />
      </Routes>
    )
  }
  return (
    <Routes>
      <Route path="/" element={<WorkflowsPage user={user} />} />
      <Route path="/credentials" element={<CredentialsPage user={user} />} />
      <Route path="/workflows/:id" element={<EditorPage />} />
      <Route path="/workflows/:id/executions/:executionId?" element={<ExecutionsPage />} />
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  )
}

const queryClient = new QueryClient({
  defaultOptions: {
    // Repeating a request the server rejected does not help.
    queries: { retry: (count, error) => count < 2 && !(error instanceof ApiError && error.status >= 400 && error.status < 500) },
  },
})
// A data router is needed to block navigation while there are unsaved changes.
const router = createBrowserRouter([{ path: '*', element: <App /> }])

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
)
