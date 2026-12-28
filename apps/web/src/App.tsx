import { lazy } from 'react'
import { Navigate, Outlet, Route, Routes } from 'react-router'
import { useMe } from '@/api/queries'
import { AppShell } from '@/components/layout/AppShell'
import { Button } from '@/components/ui/Button'
import LoginPage from '@/pages/LoginPage'

const SummaryPage = lazy(() => import('@/pages/SummaryPage'))
const BoardPage = lazy(() => import('@/pages/BoardPage'))
const MemoryPage = lazy(() => import('@/pages/MemoryPage'))
const FlowPage = lazy(() => import('@/pages/FlowPage'))
const SourcesPage = lazy(() => import('@/pages/SourcesPage'))
const AgentsPage = lazy(() => import('@/pages/AgentsPage'))
const OutputsPage = lazy(() => import('@/pages/OutputsPage'))
const IntegrationsPage = lazy(() => import('@/pages/IntegrationsPage'))
const AccessPage = lazy(() => import('@/pages/AccessPage'))
const ModesPage = lazy(() => import('@/pages/ModesPage'))
const HealthPage = lazy(() => import('@/pages/HealthPage'))
const ChatPage = lazy(() => import('@/pages/ChatPage'))

function Gate({ signedIn }: { signedIn: boolean }) {
  const me = useMe()
  if (me.isPending) return null
  if (me.isError) {
    return (
      <main className="flex min-h-svh flex-col items-center justify-center gap-3 p-6 text-center">
        <p className="text-[15px] font-medium">Could not reach the server.</p>
        <Button onClick={() => me.refetch()}>Retry</Button>
      </main>
    )
  }
  if (signedIn && !me.data) return <Navigate to="/login" replace />
  if (!signedIn && me.data) return <Navigate to="/" replace />
  return <Outlet />
}

export function App() {
  return (
    <Routes>
      <Route element={<Gate signedIn={false} />}>
        <Route path="/login" element={<LoginPage />} />
      </Route>
      <Route element={<Gate signedIn />}>
        <Route element={<AppShell />}>
          <Route index element={<SummaryPage />} />
          <Route path="/board" element={<BoardPage />} />
          <Route path="/memory" element={<MemoryPage />} />
          <Route path="/chat/:id?" element={<ChatPage />} />
          <Route path="/flow" element={<FlowPage />} />
          <Route path="/sources" element={<SourcesPage />} />
          <Route path="/agents" element={<AgentsPage />} />
          <Route path="/outputs" element={<OutputsPage />} />
          <Route path="/integrations" element={<IntegrationsPage />} />
          <Route path="/access" element={<AccessPage />} />
          <Route path="/modes" element={<ModesPage />} />
          <Route path="/health" element={<HealthPage />} />
        </Route>
      </Route>
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  )
}
