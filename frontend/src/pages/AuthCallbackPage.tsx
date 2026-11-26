import { useEffect } from 'react'
import { useNavigate } from 'react-router-dom'

export default function AuthCallbackPage() {
  const navigate = useNavigate()

  useEffect(() => {
    const hash = window.location.hash.replace(/^#/, '')
    const params = new URLSearchParams(hash)
    const token = params.get('token')
    const err = params.get('error')
    if (token) {
      localStorage.setItem('token', token)
      window.location.replace('/')
      return
    }
    if (err) {
      navigate(`/login?error=${encodeURIComponent(err)}`, { replace: true })
      return
    }
    navigate('/login', { replace: true })
  }, [navigate])

  return <p className="login-screen">Completing sign-in…</p>
}