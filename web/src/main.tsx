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

try {
  await startI18n()
} catch (error) {
  // No catalog arrived, so this is the one message that cannot be translated.
  const message = document.createElement('p')
  message.role = 'alert'
  message.textContent = 'Zappaz could not load. Check your connection and reload the page.'
  root.append(message)
  throw error
}

createRoot(root).render(
  <StrictMode>
    <BrowserRouter>
      <AppProviders>
        <App />
      </AppProviders>
    </BrowserRouter>
  </StrictMode>,
)
