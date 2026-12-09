import { StrictMode, useCallback, useEffect, useMemo, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, NavLink, Route, Routes, useNavigate } from 'react-router-dom'
import { Batch, Generate, Inpaint, Quantize, RefMod, Storyboard } from './create'
import { Enhance } from './enhance'
import { initialLang, type Key, type Lang } from './i18n'
import { api, Ctx, errorText, levels, translate, useApp, type Level, type ModelFile, type Schema, type System } from './lib'
import { JobDetail, Jobs, Models, Service, SystemPage } from './manage'
import { Create, FeatureModels } from './simple'
import './styles.css'

type Page = [path: string, key: Key, element: React.ReactNode, from?: Level]
// "from" is the lowest level that lists the page.
const pages: Page[] = [
  ['/inpaint', 'inpaint', <Inpaint />, 'advanced'], ['/storyboard', 'storyboard', <Storyboard />, 'advanced'],
  ['/batch', 'batch', <Batch />, 'advanced'], ['/refmod', 'refmod', <RefMod />, 'advanced'], ['/quantize', 'quantize', <Quantize />, 'expert'],
  ['/upscale', 'upscale', <Enhance kind="upscale" />, 'advanced'], ['/interpolate', 'interpolate', <Enhance kind="interpolate" />, 'advanced'],
  ['/jobs', 'jobs', <Jobs />], ['/models', 'models', <Models />], ['/system', 'system', <SystemPage />], ['/service', 'service', <Service />, 'expert'],
]

function Shell({ langButton }: { langButton: React.ReactNode }) {
  const { t, level, setLevel, system } = useApp()
  const navigate = useNavigate()
  const home: Page = level === 'basic' ? ['/', 'create', <Create />] : ['/', 'generate', <Generate />]
  const all = pages.map((page): Page => (page[0] === '/models' && level === 'basic' ? ['/models', 'models', <FeatureModels />] : page))
  const listed = [home, ...all.filter(([, , , from]) => !from || levels.indexOf(level) >= levels.indexOf(from))]
  return (
    <>
      <nav>
        <div className="brand">TelaDeck</div>
        <div className="segmented levels" role="group" aria-label={t('level')}>
          {levels.map((l) => (
            <button key={l} className={l === level ? 'primary' : ''} aria-pressed={l === level}
              onClick={() => { setLevel(l); navigate('/') }}>{t(`level_${l}`)}</button>
          ))}
        </div>
        {listed.map(([path, key]) => <NavLink key={path} to={path} end={path === '/'}>{t(key)}</NavLink>)}
        {langButton}
      </nav>
      <main>
        {!system.telaOK && <p className="error card">{t('telaMissing')} <code>{system.telaPath}</code></p>}
        <Routes>
          {[home, ...all].map(([path, , element]) => <Route key={path} path={path} element={element} />)}
          <Route path="/jobs/:id" element={<JobDetail />} />
        </Routes>
      </main>
    </>
  )
}

function Root() {
  const [lang, setLang] = useState<Lang>(initialLang)
  const [boot, setBoot] = useState<{ schema: Schema; system: System }>()
  const [models, setModels] = useState<ModelFile[]>([])
  const [locked, setLocked] = useState(false)
  const [cc, setCC] = useState(0)
  const [level, setLevel] = useState<Level>(() => levels.find((l) => l === localStorage.getItem('level')) ?? 'basic')
  useEffect(() => { localStorage.setItem('level', level) }, [level])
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
    <Ctx.Provider value={{ lang, t, p, models, refreshModels, cc, level, setLevel, ...boot }}>
      <BrowserRouter>
        <Shell langButton={langButton} />
      </BrowserRouter>
    </Ctx.Provider>
  )
}

createRoot(document.getElementById('root')!).render(<StrictMode><Root /></StrictMode>)
