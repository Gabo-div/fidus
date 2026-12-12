import { CircleAlert } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { ApiError } from '@/api/client'
import { useLogin } from '@/api/queries'
import { Logo } from '@/components/brand/Logo'
import { Button } from '@/components/ui/Button'
import { Field } from '@/components/ui/Field'
import { Input, PasswordInput } from '@/components/ui/Input'
import { OtpInput } from '@/components/ui/OtpInput'

function errorMessage(error: unknown) {
  if (error instanceof ApiError && error.status === 401) return 'Wrong username, password or code.'
  if (error instanceof ApiError && error.status === 429) return 'Too many attempts. Wait a minute and try again.'
  return 'Could not sign in. Check your connection.'
}

export default function LoginPage() {
  const login = useLogin()
  const navigate = useNavigate()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')

  function submit(e?: FormEvent) {
    e?.preventDefault()
    if (login.isPending || code.length !== 6) return
    login.mutate({ username, password, code }, { onSuccess: () => navigate('/', { replace: true }), onError: () => setCode('') })
  }

  return (
    <main className="flex min-h-svh flex-col items-center justify-center gap-5 bg-canvas bg-[radial-gradient(#232323_1px,transparent_1px)] [background-size:22px_22px] px-5 py-12">
      <form
        onSubmit={submit}
        className="flex w-full max-w-[400px] flex-col gap-[18px] rounded-3xl border border-line bg-[#161616] p-8 shadow-[0_32px_80px_rgba(0,0,0,0.55)]"
      >
        <div className="flex flex-col items-center gap-3.5 pb-1.5 text-center">
          <span className="rounded-2xl shadow-[0_0_0_6px_#1E1E1E]">
            <Logo size={52} />
          </span>
          <h1 className="text-2xl leading-[30px] font-semibold tracking-[-0.02em]">Sign in to Fidus</h1>
          <p className="text-sm leading-5 text-muted">With your password and the code from your authenticator app.</p>
        </div>
        <Field id="username" label="Username">
          <Input id="username" autoComplete="username" required value={username} onChange={(e) => setUsername(e.target.value)} className="h-11 text-[15px]" />
        </Field>
        <Field id="password" label="Password">
          <PasswordInput
            id="password"
            autoComplete="current-password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            className="h-11 text-[15px]"
          />
        </Field>
        <fieldset className="flex min-w-0 flex-col gap-2">
          <legend className="pb-2 text-[13px] font-medium text-ink-3">Verification code</legend>
          <OtpInput value={code} onChange={setCode} invalid={login.isError} disabled={login.isPending} />
          <span className="text-[12.5px] text-muted">You can paste the whole code; it fills every box.</span>
        </fieldset>
        {login.isError && (
          <div
            role="alert"
            className="flex items-start gap-2 rounded-xl border border-accent/35 bg-accent/8 px-3 py-2.5 text-[13px] leading-[18px] text-accent-ink"
          >
            <CircleAlert aria-hidden className="mt-px size-[15px] shrink-0" />
            {errorMessage(login.error)}
          </div>
        )}
        <Button variant="primary" size="lg" type="submit" className="justify-center" disabled={login.isPending || code.length !== 6 || !username || !password}>
          {login.isPending ? 'Signing in…' : 'Sign in'}
        </Button>
      </form>
      <p className="font-mono text-xs text-[#8A8A8A]">fidus · Latin for faithful, trustworthy</p>
    </main>
  )
}
