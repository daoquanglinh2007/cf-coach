import { useEffect, useState } from 'react'

type HealthResponse = {
  status: string
  checks: Record<string, string>
}

type HealthState =
  | { kind: 'loading' }
  | { kind: 'loaded'; data: HealthResponse }
  | { kind: 'unreachable'; message: string }

function App() {
  const [health, setHealth] = useState<HealthState>({ kind: 'loading' })

  useEffect(() => {
    const controller = new AbortController()

    fetch('/api/healthz', { signal: controller.signal })
      .then((res) => {
        // Go sends JSON even with a 503. Anything else, like Vite's empty 502
        // when the API is down, means the API itself didn't answer.
        if (!res.headers.get('content-type')?.includes('application/json')) {
          throw new Error(`The API did not respond (HTTP ${res.status})`)
        }
        return res.json() as Promise<HealthResponse>
      })
      .then((data) => setHealth({ kind: 'loaded', data }))
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        setHealth({
          kind: 'unreachable',
          message: err instanceof Error ? err.message : String(err),
        })
      })

    return () => controller.abort()
  }, [])

  const ok = health.kind === 'loaded' && health.data.status === 'ok'
  const label =
    health.kind === 'loading'
      ? 'checking…'
      : health.kind === 'loaded'
        ? health.data.status
        : 'unreachable'
  const color =
    health.kind === 'loading'
      ? 'text-slate-400'
      : ok
        ? 'text-emerald-600'
        : 'text-rose-600'

  return (
    <main className="flex min-h-screen items-center justify-center bg-slate-50 p-4">
      <div className="w-full max-w-sm rounded-2xl bg-white p-8 shadow-md ring-1 ring-slate-200">
        <h1 className="text-xl font-semibold text-slate-900">CF Coach</h1>
        <p className={`mt-4 text-2xl font-bold ${color}`}>API: {label}</p>

        {health.kind === 'loaded' && (
          <ul className="mt-4 space-y-1 text-sm text-slate-600">
            {Object.entries(health.data.checks).map(([name, value]) => (
              <li key={name} className="flex justify-between gap-4">
                <span className="font-medium">{name}</span>
                <span className={value === 'ok' ? 'text-emerald-600' : 'truncate text-rose-600'}>
                  {value}
                </span>
              </li>
            ))}
          </ul>
        )}

        {health.kind === 'unreachable' && (
          <p className="mt-4 text-sm text-rose-600">{health.message}</p>
        )}
      </div>
    </main>
  )
}

export default App