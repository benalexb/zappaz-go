import './configure-zod.ts'

import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router'

import App from '@/App'
import { AppProviders } from '@/components/app-providers'
import { startI18n } from '@/i18n/start'
import '@/global.css'

const root = document.getElementById('root')
if (!root) throw new Error('Root element not found')

// When it fails, public/load-error.js shows the message of index.html.
await startI18n()

createRoot(root).render(
  <StrictMode>
    <BrowserRouter>
      <AppProviders>
        <App />
      </AppProviders>
    </BrowserRouter>
  </StrictMode>,
)
