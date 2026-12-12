import React from 'react'
import ReactDOM from 'react-dom/client'
import { BrowserRouter } from 'react-router-dom'
import App from './App'
import { AuthProvider } from './auth'
import { ShellProvider } from './context/ShellContext'
import { ConfirmProvider } from './components/Confirm'
import { ToastProvider } from './components/Toast'
// Fonts are bundled (no requests to Google Fonts from a self-hosted dashboard).
import '@fontsource-variable/manrope'
import '@fontsource/jetbrains-mono/400.css'
import '@fontsource/jetbrains-mono/500.css'
import './system.css'

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <BrowserRouter>
      <AuthProvider>
        <ShellProvider>
          <ToastProvider>
            <ConfirmProvider>
              <App />
            </ConfirmProvider>
          </ToastProvider>
        </ShellProvider>
      </AuthProvider>
    </BrowserRouter>
  </React.StrictMode>,
)