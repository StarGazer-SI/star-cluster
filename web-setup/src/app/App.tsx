import { useState } from 'react'
import { DownloadPage } from '@/pages/DownloadPage'
import { SetupWizardPage } from '@/pages/SetupWizardPage'

const isPublicDownloadSite = import.meta.env.VITE_PUBLIC_DOWNLOAD_SITE === 'true'

function resolveInitialView(): 'setup' | 'download' {
  if (isPublicDownloadSite) return 'download'
  if (typeof window === 'undefined') return 'setup'
  const params = new URLSearchParams(window.location.search)
  return params.get('view') === 'download' ? 'download' : 'setup'
}

export function App() {
  const [view, setView] = useState<'setup' | 'download'>(resolveInitialView)

  if (view === 'download') {
    return (
      <DownloadPage
        onOpenSetup={isPublicDownloadSite ? undefined : () => setView('setup')}
      />
    )
  }

  return <SetupWizardPage onOpenDownloadPage={() => setView('download')} />
}
