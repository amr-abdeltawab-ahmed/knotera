import { Link } from 'react-router'
import { useSignIn } from '../api/auth'
import { ApiError } from '../api/client'
import { Knot } from '../Knot'
import { Alert, Button, inputClass } from '../ui'

export function AuthPage({ action }: { action: 'login' | 'register' }) {
  const signIn = useSignIn(action)
  const isLogin = action === 'login'
  const details = signIn.error instanceof ApiError ? signIn.error.details : []

  return (
    <div className="grid min-h-full bg-white md:grid-cols-[1.1fr_1fr]">
      <div className="flex flex-col items-center justify-center gap-6 bg-petrol p-8 text-white md:gap-10 md:p-12">
        <Knot className="w-36 md:w-[min(26rem,80%)]" cord="var(--color-marigold)" gap="var(--color-petrol)" flecks="#fff3d6" />
        <p className="max-w-md text-center text-2xl font-bold tracking-tight text-balance md:text-4xl">
          Tie your tools together
        </p>
      </div>
      <main className="flex items-center justify-center p-6 md:p-12">
        <div className="w-full max-w-sm">
          <h1 className="text-3xl font-bold tracking-tight">{isLogin ? 'Sign in to Knotera' : 'Create your account'}</h1>
          <form
            className="mt-8 space-y-5"
            onSubmit={(event) => {
              event.preventDefault()
              const form = new FormData(event.currentTarget)
              signIn.mutate({ email: String(form.get('email')), password: String(form.get('password')) })
            }}
          >
            <label className="block text-sm font-semibold">
              Email
              <input className={`${inputClass} mt-1 font-normal`} name="email" type="email" autoComplete="email" required />
            </label>
            <label className="block text-sm font-semibold">
              Password
              <input
                className={`${inputClass} mt-1 font-normal`}
                name="password"
                type="password"
                autoComplete={isLogin ? 'current-password' : 'new-password'}
                minLength={isLogin ? undefined : 12}
                required
              />
              {!isLogin && <span className="mt-1 block font-normal text-muted">At least 12 characters</span>}
            </label>
            {signIn.error && (
              <Alert>
                {details.length ? details.map((d) => <p key={d.field}><span className="capitalize">{d.field}</span> {d.message}</p>) : signIn.error.message}
              </Alert>
            )}
            <Button type="submit" look="primary" className="w-full py-2.5" disabled={signIn.isPending}>
              {isLogin ? 'Sign in' : 'Create account'}
            </Button>
          </form>
          <p className="mt-6 text-sm text-muted">
            {isLogin ? 'New here? ' : 'Already have an account? '}
            <Link className="font-semibold text-petrol underline underline-offset-2" to={isLogin ? '/register' : '/login'}>
              {isLogin ? 'Create an account' : 'Sign in'}
            </Link>
          </p>
        </div>
      </main>
    </div>
  )
}
