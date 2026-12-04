import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import MapView from './MapView'
import { ArcPopup, Detail, Empty, EventCard, FlowList, Ticker, Toast, TopBar } from './components'
import { CATEGORY, FLOW_COLOR, api, relOf } from './api'
import type { Flow, FlowArc, Quote, RadarEvent, Stats, User } from './api'

type Tab = 'all' | 'conflict' | 'capital' | 'policy' | 'tech' | 'mine' | 'top' | 'funds'

const TABS: { id: Tab; zh: string }[] = [
  { id: 'all', zh: '全部' },
  { id: 'conflict', zh: '局势' },
  { id: 'capital', zh: '资本' },
  { id: 'mine', zh: '与我相关' },
  { id: 'funds', zh: '资金' },
  { id: 'policy', zh: '政策' },
  { id: 'tech', zh: '科技' },
  { id: 'top', zh: '5分' },
]

function matchTab(ev: RadarEvent, tab: Tab, user: string): boolean {
  switch (tab) {
    case 'conflict':
      return ev.category === 'conflict' || ev.category === 'disaster'
    case 'capital':
      return ev.category === 'markets' || ev.category === 'macro' || ev.category === 'energy'
    case 'policy':
      return ev.category === 'policy'
    case 'tech':
      return ev.category === 'tech'
    case 'mine':
      return relOf(ev, user) >= 2
    case 'top':
      return ev.importance >= 5
    default:
      return true
  }
}

const useCompact = () => {
  const q = '(max-width: 767px)'
  const [compact, setCompact] = useState(() => window.matchMedia(q).matches)
  useEffect(() => {
    const m = window.matchMedia(q)
    const on = () => setCompact(m.matches)
    m.addEventListener('change', on)
    return () => m.removeEventListener('change', on)
  }, [])
  return compact
}

const stored = (k: string, def: boolean) => {
  const v = localStorage.getItem(k)
  return v === null ? def : v === '1'
}

// The reader comes from ?u= (links in notifications), then the last choice on
// this device; it is resolved against the user list once that loads.
function initialUser(): string {
  const u = new URLSearchParams(window.location.search).get('u')
  if (u) localStorage.setItem('wr.user', u)
  return u ?? localStorage.getItem('wr.user') ?? ''
}

function hashEventId(): number | null {
  const m = window.location.hash.match(/^#\/e\/(\d+)/)
  return m ? Number(m[1]) : null
}

let audio: AudioContext | null = null
function beep() {
  try {
    audio ??= new AudioContext()
    const ctx = audio
    if (ctx.state === 'suspended') void ctx.resume()
    ;[0, 0.18].forEach((dt) => {
      const o = ctx.createOscillator()
      const g = ctx.createGain()
      o.type = 'square'
      o.frequency.value = 1320
      g.gain.setValueAtTime(0.0001, ctx.currentTime + dt)
      g.gain.exponentialRampToValueAtTime(0.08, ctx.currentTime + dt + 0.01)
      g.gain.exponentialRampToValueAtTime(0.0001, ctx.currentTime + dt + 0.12)
      o.connect(g).connect(ctx.destination)
      o.start(ctx.currentTime + dt)
      o.stop(ctx.currentTime + dt + 0.13)
    })
  } catch {
    /* audio unavailable */
  }
}

export default function App() {
  const compact = useCompact()
  const [events, setEvents] = useState<Map<number, RadarEvent>>(new Map())
  const eventsRef = useRef(events)
  eventsRef.current = events
  const [loaded, setLoaded] = useState(false)
  const [arcs, setArcs] = useState<FlowArc[]>([])
  const [flows, setFlows] = useState<Flow[]>([])
  const [quotes, setQuotes] = useState<Quote[]>([])
  const [stats, setStats] = useState<Stats | null>(null)
  const [live, setLive] = useState(false)
  const [tab, setTab] = useState<Tab>('all')
  const [minImp, setMinImp] = useState(3)
  const [selectedId, setSelectedId] = useState<number | null>(null)
  const [detailId, setDetailId] = useState<number | null>(hashEventId())
  const [focus, setFocus] = useState<{ lat: number; lon: number; seq: number } | null>(null)
  const [arcPopup, setArcPopup] = useState<FlowArc | null>(null)
  const [toast, setToast] = useState<RadarEvent | null>(null)
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000))
  const [showFlows, setShowFlows] = useState(() => stored('wr.flows', !window.matchMedia('(max-width: 767px)').matches))
  const [sound, setSound] = useState(() => stored('wr.sound', true))
  const [users, setUsers] = useState<User[]>([])
  const [user, setUser] = useState(initialUser)
  const soundRef = useRef(sound)
  soundRef.current = sound
  const listRef = useRef<HTMLDivElement>(null)

  const arcLimit = compact ? 8 : 15

  const loadEvents = useCallback(async () => {
    try {
      const list = await api.events(2)
      setEvents(new Map(list.map((e) => [e.id, e])))
      setLoaded(true)
    } catch {
      /* retried on the next interval */
    }
  }, [])
  const loadFlows = useCallback(async () => {
    try {
      const [a, f] = await Promise.all([api.arcs(arcLimit), api.flows()])
      setArcs(a)
      setFlows(f)
    } catch {
      /* ignore */
    }
  }, [arcLimit])
  const loadStats = useCallback(() => api.stats(user).then(setStats).catch(() => {}), [user])

  useEffect(() => {
    api
      .users()
      .then((list) => {
        setUsers(list)
        setUser((u) => (list.some((x) => x.id === u) ? u : (list[0]?.id ?? '')))
      })
      .catch(() => {})
  }, [])

  const chooseUser = (id: string) => {
    localStorage.setItem('wr.user', id)
    setUser(id)
    const url = new URL(window.location.href)
    url.searchParams.set('u', id)
    history.replaceState(null, '', url)
  }

  useEffect(() => {
    void loadEvents()
    void loadFlows()
    void loadStats()
    api.markets().then(setQuotes).catch(() => {})
    const t1 = setInterval(loadEvents, 5 * 60_000)
    const t2 = setInterval(loadFlows, 5 * 60_000)
    const t3 = setInterval(loadStats, 60_000)
    const t4 = setInterval(() => setNow(Math.floor(Date.now() / 1000)), 1000)
    return () => [t1, t2, t3, t4].forEach(clearInterval)
  }, [loadEvents, loadFlows, loadStats])

  // Live stream.
  useEffect(() => {
    const es = new EventSource('/api/stream')
    es.onopen = () => setLive(true)
    es.onerror = () => setLive(false)
    const upsert = (raw: MessageEvent, created: boolean) => {
      const ev = JSON.parse(raw.data) as RadarEvent
      const old = eventsRef.current.get(ev.id)
      const becameTop = ev.importance >= 5 && (created || !old || old.importance < 5)
      setEvents((prev) => new Map(prev).set(ev.id, ev))
      if (becameTop) {
        setToast(ev)
        if (soundRef.current) beep()
      }
      if (ev.flow) void loadFlows()
    }
    es.addEventListener('event.new', (e) => upsert(e as MessageEvent, true))
    es.addEventListener('event.update', (e) => upsert(e as MessageEvent, false))
    es.addEventListener('markets', (e) => {
      const qs = JSON.parse((e as MessageEvent).data) as Quote[]
      setQuotes((prev) => {
        const m = new Map(prev.map((q) => [q.symbol, q]))
        qs.forEach((q) => m.set(q.symbol, { ...m.get(q.symbol), ...q }))
        return prev.length ? prev.map((q) => m.get(q.symbol)!) : qs
      })
    })
    return () => es.close()
  }, [loadFlows])

  useEffect(() => {
    const on = () => setDetailId(hashEventId())
    window.addEventListener('hashchange', on)
    return () => window.removeEventListener('hashchange', on)
  }, [])

  // Unlock audio on the first interaction (iOS requires a gesture).
  useEffect(() => {
    const unlock = () => {
      try {
        audio ??= new AudioContext()
        void audio.resume()
      } catch {
        /* ignore */
      }
      window.removeEventListener('pointerdown', unlock)
    }
    window.addEventListener('pointerdown', unlock)
    return () => window.removeEventListener('pointerdown', unlock)
  }, [])

  const all = useMemo(
    () => [...events.values()].sort((a, b) => b.last_updated - a.last_updated),
    [events],
  )
  // Directly relevant events show whatever the importance filter says:
  // industry news is rarely world news.
  const visible = useMemo(
    () =>
      all.filter(
        (e) => (e.importance >= minImp || relOf(e, user) >= 3) && (tab === 'funds' || matchTab(e, tab, user)),
      ),
    [all, minImp, tab, user],
  )
  const mapEvents = useMemo(() => visible.filter((e) => e.has_geo).slice(0, compact ? 90 : 160), [visible, compact])

  const openDetail = (id: number) => {
    window.location.hash = `#/e/${id}`
  }
  const closeDetail = () => {
    history.replaceState(null, '', window.location.pathname + window.location.search)
    setDetailId(null)
  }

  const selectFromMap = (id: number) => {
    setSelectedId(id)
    setArcPopup(null)
    const el = document.getElementById(`ev-${id}`)
    if (el) el.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
    else openDetail(id)
  }
  const selectFromList = (ev: RadarEvent) => {
    if (selectedId === ev.id) {
      openDetail(ev.id)
      return
    }
    setSelectedId(ev.id)
    if (ev.has_geo) setFocus({ lat: ev.lat, lon: ev.lon, seq: Date.now() })
  }

  const toggle = (k: string, v: boolean, set: (b: boolean) => void) => {
    localStorage.setItem(k, v ? '1' : '0')
    set(v)
  }

  return (
    <div className="crt flex h-[100dvh] flex-col bg-ink font-mono text-[#cfeef4]">
      <TopBar
        stats={stats}
        live={live}
        now={now}
        showFlows={showFlows}
        sound={sound}
        onToggleFlows={() => toggle('wr.flows', !showFlows, setShowFlows)}
        onToggleSound={() => toggle('wr.sound', !sound, setSound)}
        users={users}
        user={user}
        onUser={chooseUser}
      />
      <main className="flex min-h-0 flex-1 flex-col md:flex-row">
        <section className="relative h-[min(38vh,64vw)] shrink-0 border-b border-line md:h-auto md:flex-1 md:border-b-0">
          <MapView
            events={mapEvents}
            arcs={arcs}
            showFlows={showFlows}
            selectedId={selectedId}
            focus={focus}
            compact={compact}
            now={now}
            onSelectEvent={selectFromMap}
            onSelectArc={(a) => setArcPopup(a)}
          />
          <div className="pointer-events-none absolute left-2 top-2 text-[10px] text-cyan-dim">
            <div>TRACKING {mapEvents.length} EVENTS · ≥{minImp}</div>
            {showFlows && <div>FLOWS {arcs.length} · 24H</div>}
          </div>
          {!compact && <Legend showFlows={showFlows} />}
          {arcPopup && <ArcPopup arc={arcPopup} onClose={() => setArcPopup(null)} onOpen={openDetail} />}
        </section>

        <aside className="flex min-h-0 flex-1 flex-col border-line md:w-[34%] md:min-w-[340px] md:max-w-[480px] md:flex-none md:border-l">
          <nav className="no-scrollbar flex shrink-0 gap-1 overflow-x-auto border-b border-line px-2 py-1.5">
            {TABS.map((t) => (
              <button key={t.id} className={`tab ${tab === t.id ? 'tab-on' : ''}`} onClick={() => setTab(t.id)}>
                {t.zh}
              </button>
            ))}
          </nav>
          {tab !== 'funds' && (
            <div className="flex shrink-0 items-center gap-1 px-2 py-1 text-[10px] text-cyan-dim">
              <span>重要度</span>
              {[2, 3, 4].map((n) => (
                <button key={n} className={`seg ${minImp === n ? 'seg-on' : ''}`} onClick={() => setMinImp(n)}>
                  ≥{n}
                </button>
              ))}
              <span className="ml-auto">{visible.length} 条 · 48h</span>
            </div>
          )}
          <div ref={listRef} className="min-h-0 flex-1 overflow-y-auto px-2 pb-3">
            {tab === 'funds' ? (
              <FlowList flows={flows} now={now} onOpen={openDetail} />
            ) : !loaded ? (
              <Empty text="正在接收信号…" />
            ) : visible.length === 0 ? (
              <Empty text="这个分类下暂时没有事件，可以把重要度调低看看" />
            ) : (
              <div className="flex flex-col gap-1.5">
                {visible.map((ev) => (
                  <div key={ev.id}>
                    <EventCard ev={ev} user={user} now={now} selected={ev.id === selectedId} onClick={() => selectFromList(ev)} />
                    {ev.id === selectedId && (
                      <button className="w-full py-1 text-right text-[11px] text-cyan" onClick={() => openDetail(ev.id)}>
                        展开详情 ›
                      </button>
                    )}
                  </div>
                ))}
              </div>
            )}
          </div>
        </aside>
      </main>
      <Ticker quotes={quotes} />
      {toast && (
        <Toast
          ev={toast}
          onOpen={() => {
            openDetail(toast.id)
            setToast(null)
          }}
          onClose={() => setToast(null)}
        />
      )}
      {detailId !== null && <Detail id={detailId} user={user} now={now} onClose={closeDetail} />}
    </div>
  )
}

function Legend({ showFlows }: { showFlows: boolean }) {
  return (
    <div className="pointer-events-none absolute bottom-2 left-2 border border-line/70 bg-ink/70 px-2 py-1.5 text-[10px] text-cyan-dim">
      <div className="flex flex-wrap gap-x-2.5 gap-y-0.5">
        {Object.entries(CATEGORY).filter(([k]) => k !== 'other').map(([k, v]) => (
          <span key={k} className="inline-flex items-center gap-1">
            <span className="h-2 w-2 rounded-full" style={{ background: v.color }} />
            {v.zh}
          </span>
        ))}
      </div>
      {showFlows && (
        <div className="mt-1 flex gap-2.5">
          <span style={{ color: FLOW_COLOR.in }}>━ 流入中国/香港</span>
          <span style={{ color: FLOW_COLOR.out }}>━ 流出</span>
          <span style={{ color: FLOW_COLOR.other }}>━ 其他</span>
        </div>
      )}
      {showFlows && <div className="mt-0.5">弧线 = 新闻报道的资金事件，非全量资金流</div>}
    </div>
  )
}
