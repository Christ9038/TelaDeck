import { StrictMode, useCallback, useEffect, useMemo, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, NavLink, Route, Routes } from 'react-router-dom'
import { Batch, Generate, Inpaint, Quantize, RefMod, Storyboard } from './create'
import { initialLang, type Key, type Lang } from './i18n'
import { api, Ctx, errorText, translate, type ModelFile, type Schema, type System } from './lib'
import { JobDetail, Jobs, Models, Service, SystemPage } from './manage'
import './styles.css'

const pages: [path: string, key: Key, element: React.ReactNode][] = [
  ['/', 'generate', <Generate />], ['/inpaint', 'inpaint', <Inpaint />], ['/storyboard', 'storyboard', <Storyboard />],
  ['/batch', 'batch', <Batch />], ['/refmod', 'refmod', <RefMod />], ['/quantize', 'quantize', <Quantize />],
  ['/jobs', 'jobs', <Jobs />], ['/models', 'models', <Models />], ['/system', 'system', <SystemPage />], ['/service', 'service', <Service />],
]

function Root() {
  const [lang, setLang] = useState<Lang>(initialLang)
  const [boot, setBoot] = useState<{ schema: Schema; system: System }>()
  const [models, setModels] = useState<ModelFile[]>([])
  const [locked, setLocked] = useState(false)
  const [cc, setCC] = useState(0)
  const [token, setToken] = useState('')
  const [error, setError] = useState('')
  const { t, p } = useMemo(() => translate(lang), [lang])

  useEffect(() => { localStorage.setItem('lang', lang); document.documentElement.lang = lang }, [lang])
  const refreshModels = useCallback(() => {
    api<{ installed: ModelFile[] }>('/api/models').then((m) => setModels(m.installed), () => {})
  }, [])
  const load = useCallback(async () => {
    try {
      const [schema, system] = await Promise.all([api<Schema>('/api/schema'), api<System>('/api/system')])
      setBoot({ schema, system })
      setLocked(false)
      refreshModels()
      api<{ gpu?: { cc?: number } }>('/api/doctor').then((d) => setCC(d.gpu?.cc ?? 0), () => {})
    } catch (e) {
      setError(errorText(e, lang))
    }
  }, [refreshModels])
  useEffect(() => {
    const lock = () => setLocked(true)
    window.addEventListener('unauthorized', lock)
    load()
    return () => window.removeEventListener('unauthorized', lock)
  }, [load])

  const langButton = <button className="lang" onClick={() => setLang(lang === 'en' ? 'zh' : 'en')}>{lang === 'en' ? '中文' : 'English'}</button>

  if (locked) {
    const login = async (e: React.FormEvent) => {
      e.preventDefault()
      try {
        await api('/api/login', 'POST', { token: token.trim() })
        setError('')
        await load()
      } catch (err) {
        setError(errorText(err, lang))
      }
    }
    return (
      <form className="login card" onSubmit={login}>
        <h1>TelaDeck</h1>
        <label className="field">{t('token')}<input type="password" autoFocus value={token} onChange={(e) => setToken(e.target.value)} /></label>
        <small>{t('tokenHint')}</small>
        {error && <p className="error">{error}</p>}
        <div className="row"><button className="primary">{t('signIn')}</button>{langButton}</div>
      </form>
    )
  }
  if (!boot) return <p className="login">{error || '…'}</p>

  return (
    <Ctx.Provider value={{ lang, t, p, models, refreshModels, cc, ...boot }}>
      <BrowserRouter>
        <nav>
          <div className="brand">TelaDeck</div>
          {pages.map(([path, key]) => <NavLink key={path} to={path} end={path === '/'}>{t(key)}</NavLink>)}
          {langButton}
        </nav>
        <main>
          {!boot.system.telaOK && <p className="error card">{t('telaMissing')} <code>{boot.system.telaPath}</code></p>}
          <Routes>
            {pages.map(([path, , element]) => <Route key={path} path={path} element={element} />)}
            <Route path="/jobs/:id" element={<JobDetail />} />
          </Routes>
        </main>
      </BrowserRouter>
    </Ctx.Provider>
  )
}

createRoot(document.getElementById('root')!).render(<StrictMode><Root /></StrictMode>)
