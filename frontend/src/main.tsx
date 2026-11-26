import React from 'react'
import ReactDOM from 'react-dom/client'
import { BrowserRouter } from 'react-router-dom'
import App from './App'
import { AuthProvider } from './auth'
import { ShellProvider } from './context/ShellContext'
import { ConfirmProvider } from './components/Confirm'
import { ToastProvider } from './components/Toast'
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