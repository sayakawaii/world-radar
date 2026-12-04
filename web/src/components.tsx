import { useEffect, useState } from 'react'
import {
  CATEGORY, FLOW_COLOR, FLOW_TYPE, ago, clock, countryName, flowDirection, formatUSD, relOf,
} from './api'
import type { Flow, FlowArc, Quote, RadarEvent, Stats, User } from './api'

export function Pips({ n }: { n: number }) {
  return (
    <span className="tracking-[-1px]" aria-label={`重要度 ${n}`}>
      {[1, 2, 3, 4, 5].map((i) => (
        <span key={i} className={i <= n ? (n >= 5 ? 'text-alert' : n >= 4 ? 'text-amber' : 'text-cyan') : 'text-line'}>
          ▮
        </span>
      ))}
    </span>
  )
}

export function CategoryTag({ c }: { c: RadarEvent['category'] }) {
  const meta = CATEGORY[c] ?? CATEGORY.other
  return (
    <span className="rounded-sm border px-1 text-[10px] leading-4" style={{ color: meta.color, borderColor: meta.color + '66' }}>
      {meta.zh}
    </span>
  )
}

export function TopBar(props: {
  stats: Stats | null
  live: boolean
  now: number
  showFlows: boolean
  sound: boolean
  onToggleFlows: () => void
  onToggleSound: () => void
  users: User[]
  user: string
  onUser: (id: string) => void
}) {
  const s = props.stats
  return (
    <header className="flex items-center gap-3 border-b border-line bg-panel/80 px-3 py-1.5 text-[11px] md:text-xs">
      <div className="flex items-center gap-2">
        <span className="glow font-bold tracking-[0.2em] text-cyan">WORLD RADAR</span>
        <span className={`inline-flex items-center gap-1 ${props.live ? 'text-phosphor' : 'text-alert'}`}>
          <span className={`h-1.5 w-1.5 rounded-full ${props.live ? 'animate-pulse bg-phosphor' : 'bg-alert'}`} />
          {props.live ? 'LIVE' : 'OFFLINE'}
        </span>
      </div>
      <div className="hidden gap-3 text-cyan-dim sm:flex">
        <span>北京 <span className="text-cyan">{clock(props.now, 'Asia/Shanghai')}</span></span>
        <span>UTC <span className="text-cyan">{clock(props.now, 'UTC')}</span></span>
      </div>
      {s && (
        <div className="hidden gap-3 text-cyan-dim lg:flex">
          <span>信源 <span className="text-cyan">{s.sources_ok}/{s.sources_total}</span></span>
          <span>24h 事件 <span className="text-cyan">{s.stats.events_24h}</span></span>
          <span>重要 <span className="text-amber">{s.stats.important_24h}</span></span>
          <span>推送 <span className="text-cyan">{s.stats.pushes_today}/{s.push_cap}</span></span>
        </div>
      )}
      <div className="ml-auto flex gap-1.5">
        {props.users.length > 1 && (
          <select
            className="toggle toggle-on cursor-pointer bg-transparent"
            value={props.user}
            onChange={(e) => props.onUser(e.target.value)}
            aria-label="切换读者"
          >
            {props.users.map((u) => (
              <option key={u.id} value={u.id} className="bg-ink">
                {u.name}
              </option>
            ))}
          </select>
        )}
        <button className={`toggle ${props.showFlows ? 'toggle-on' : ''}`} onClick={props.onToggleFlows}>
          资金流
        </button>
        <button className={`toggle ${props.sound ? 'toggle-on' : ''}`} onClick={props.onToggleSound}>
          {props.sound ? '提示音 开' : '提示音 关'}
        </button>
      </div>
    </header>
  )
}

export function Ticker({ quotes }: { quotes: Quote[] }) {
  if (quotes.length === 0) {
    return <div className="border-t border-line bg-panel/80 px-3 py-1 text-[11px] text-cyan-dim">行情加载中…</div>
  }
  const row = quotes.map((q) => (
    <span key={q.symbol} className="mx-4 inline-flex gap-1.5 whitespace-nowrap">
      <span className="text-cyan-dim">{q.name}</span>
      <span className="text-[#d8f6fb]">{fmtPrice(q)}</span>
      <span className={q.change_pct >= 0 ? 'text-phosphor' : 'text-alert'}>
        {q.change_pct >= 0 ? '▲' : '▼'}{Math.abs(q.change_pct).toFixed(2)}%
      </span>
    </span>
  ))
  return (
    <div className="ticker overflow-hidden border-t border-line bg-panel/80 py-1 text-[11px] md:text-xs">
      <div className="ticker-track inline-block whitespace-nowrap">
        {row}
        {row}
      </div>
    </div>
  )
}

function fmtPrice(q: Quote) {
  if (q.symbol.endsWith('CNY=X') || q.symbol === '^TNX') {
    return q.price.toFixed(q.symbol === '^TNX' ? 3 : 4)
  }
  if (q.price >= 10000) return q.price.toLocaleString('en-US', { maximumFractionDigits: 0 })
  return q.price.toLocaleString('en-US', { maximumFractionDigits: 2 })
}

export function EventCard(props: { ev: RadarEvent; user: string; now: number; selected: boolean; onClick: () => void }) {
  const { ev, now } = props
  const rel = relOf(ev, props.user)
  return (
    <button
      id={`ev-${ev.id}`}
      onClick={props.onClick}
      className={`card w-full text-left ${props.selected ? 'card-selected' : ''} ${ev.importance >= 5 ? 'card-top' : ''}`}
    >
      <div className="mb-1 flex items-center gap-2 text-[10px] text-cyan-dim">
        <Pips n={ev.importance} />
        <CategoryTag c={ev.category} />
        {rel >= 2 && <span className="rounded-sm bg-phosphor/15 px-1 text-phosphor">与我相关</span>}
        {ev.nature === 'opinion' && <span className="rounded-sm bg-amber/15 px-1 text-amber">观点</span>}
        {ev.flow && <span className="text-phosphor">{formatUSD(ev.flow.amount_usd)}</span>}
        <span className="ml-auto whitespace-nowrap">{ago(ev.last_updated, now)}</span>
      </div>
      <div className="text-[13px] leading-snug text-[#e4fbff]">{ev.title}</div>
      <div className="mt-1 line-clamp-2 text-[11px] leading-relaxed text-[#8fb6c0]">{ev.summary}</div>
      <div className="mt-1 flex gap-2 text-[10px] text-cyan-dim">
        {ev.country && <span>◉ {ev.city || countryName(ev.country)}</span>}
        <span className="truncate">{(ev.sources ?? []).slice(0, 3).join(' / ')}</span>
        {ev.item_count > 1 && <span className="ml-auto whitespace-nowrap">{ev.item_count} 条报道</span>}
      </div>
    </button>
  )
}

export function FlowList(props: { flows: Flow[]; now: number; onOpen: (eventId: number) => void }) {
  if (props.flows.length === 0) {
    return <Empty text="过去 72 小时还没有带金额的资金事件" />
  }
  return (
    <div className="flex flex-col gap-1.5">
      <p className="px-1 text-[10px] leading-relaxed text-cyan-dim">
        数据口径：这里是新闻报道过、写明金额和起止地的资金事件，不是全量的真实资金流。金额按美元折算。
      </p>
      {props.flows.map((f) => {
        const dir = flowDirection(f.from, f.to)
        return (
          <button key={f.id} className="card text-left" onClick={() => props.onOpen(f.event_id)}>
            <div className="flex items-center gap-2 text-[11px]">
              <span style={{ color: FLOW_COLOR[dir] }} className="font-bold">{formatUSD(f.amount_usd)}</span>
              <span className="text-[#d8f6fb]">{countryName(f.from)} → {countryName(f.to)}</span>
              <span className="rounded-sm border border-line px-1 text-[10px] text-cyan-dim">{FLOW_TYPE[f.type] ?? f.type}</span>
              <span className="ml-auto text-[10px] text-cyan-dim">{ago(f.created_at, props.now)}</span>
            </div>
            <div className="mt-1 text-[12px] text-[#a9cbd3]">{f.label || f.title}</div>
          </button>
        )
      })}
    </div>
  )
}

export function Empty({ text }: { text: string }) {
  return <div className="px-3 py-8 text-center text-xs text-cyan-dim">{text}</div>
}

export function Detail(props: { id: number; user: string; now: number; onClose: () => void }) {
  const [ev, setEv] = useState<RadarEvent | null>(null)
  const [err, setErr] = useState(false)
  useEffect(() => {
    let alive = true
    setEv(null)
    setErr(false)
    fetch(`/api/events/${props.id}`)
      .then((r) => (r.ok ? r.json() : Promise.reject(r.status)))
      .then((d) => alive && setEv(d))
      .catch(() => alive && setErr(true))
    return () => {
      alive = false
    }
  }, [props.id])

  return (
    <div className="detail-backdrop" onClick={props.onClose}>
      <div className="detail" onClick={(e) => e.stopPropagation()} role="dialog">
        <div className="flex items-center justify-between border-b border-line px-3 py-2 text-[11px] text-cyan-dim">
          <span>EVENT #{props.id}</span>
          <button className="toggle" onClick={props.onClose}>关闭 ✕</button>
        </div>
        {err && <Empty text="事件不存在或已过期" />}
        {!ev && !err && <Empty text="加载中…" />}
        {ev && (
          <div className="overflow-y-auto px-3 py-3 text-[13px] leading-relaxed">
            <div className="mb-2 flex flex-wrap items-center gap-2 text-[11px]">
              <Pips n={ev.importance} />
              <CategoryTag c={ev.category} />
              {relOf(ev, props.user) >= 2 && (
                <span className="rounded-sm bg-phosphor/15 px-1 text-phosphor">与我相关 {relOf(ev, props.user)}/3</span>
              )}
              <span className={`rounded-sm px-1 ${ev.nature === 'opinion' ? 'bg-amber/15 text-amber' : 'bg-cyan/10 text-cyan'}`}>
                {ev.nature === 'opinion' ? '预测 / 观点' : '已发生的事实'}
              </span>
            </div>
            <h2 className="glow mb-2 text-base text-[#effdff]">{ev.title}</h2>
            <p className="mb-3 text-[#b9dbe2]">{ev.summary}</p>
            {ev.flow && (
              <Section title="资金流向">
                <span style={{ color: FLOW_COLOR[flowDirection(ev.flow.from, ev.flow.to)] }} className="font-bold">
                  {formatUSD(ev.flow.amount_usd)}
                </span>{' '}
                {countryName(ev.flow.from)} → {countryName(ev.flow.to)} · {FLOW_TYPE[ev.flow.type] ?? ev.flow.type}
                {ev.flow.label && <div className="text-[#8fb6c0]">{ev.flow.label}</div>}
              </Section>
            )}
            {ev.market_impact && <Section title="市场影响">{ev.market_impact}</Section>}
            {ev.mechanism && <Section title="机制解读">{ev.mechanism}</Section>}
            <Section title="地点与时间">
              {ev.country ? `${countryName(ev.country)}${ev.city ? ' · ' + ev.city : ''}` : '无明确地点'} · 首次出现{' '}
              {ago(ev.first_seen, props.now)} · 最近更新 {ago(ev.last_updated, props.now)}
            </Section>
            <Section title={`原始报道（${ev.items?.length ?? 0}）`}>
              <ul className="flex flex-col gap-1.5">
                {(ev.items ?? []).map((it) => (
                  <li key={it.id} className="text-[12px]">
                    <a href={it.url.startsWith('http') ? it.url : undefined} target="_blank" rel="noreferrer noopener"
                      className="text-cyan underline decoration-line underline-offset-2 hover:decoration-cyan">
                      {it.title}
                    </a>
                    <div className="text-[10px] text-cyan-dim">
                      {it.source_name} · {new Date(it.published_at * 1000).toLocaleString('zh-CN', { hour12: false })}
                    </div>
                  </li>
                ))}
              </ul>
            </Section>
          </div>
        )}
      </div>
    </div>
  )
}

function Section(props: { title: string; children: React.ReactNode }) {
  return (
    <div className="mb-3 border-l-2 border-line pl-2">
      <div className="mb-0.5 text-[10px] tracking-widest text-cyan-dim">{props.title}</div>
      <div className="text-[13px] text-[#cfeef4]">{props.children}</div>
    </div>
  )
}

export function ArcPopup(props: { arc: FlowArc; onClose: () => void; onOpen: (id: number) => void }) {
  const a = props.arc
  const color = FLOW_COLOR[flowDirection(a.from, a.to)]
  return (
    <div className="absolute bottom-2 left-2 z-10 max-w-[90%] border border-line bg-panel/95 p-2 text-[11px] md:max-w-sm">
      <div className="mb-1 flex items-center gap-2">
        <span style={{ color }} className="font-bold">{formatUSD(a.amount_usd)}</span>
        <span className="text-[#d8f6fb]">{countryName(a.from)} → {countryName(a.to)}</span>
        <button className="ml-auto text-cyan-dim" onClick={props.onClose}>✕</button>
      </div>
      {a.flows.slice(0, 5).map((f) => (
        <button key={f.id} className="block w-full truncate py-0.5 text-left text-[#a9cbd3] hover:text-cyan"
          onClick={() => props.onOpen(f.event_id)}>
          · {formatUSD(f.amount_usd)} {f.label || f.title}
        </button>
      ))}
    </div>
  )
}

export function Toast(props: { ev: RadarEvent; onOpen: () => void; onClose: () => void }) {
  useEffect(() => {
    const t = setTimeout(props.onClose, 12000)
    return () => clearTimeout(t)
  }, [props.ev.id])
  return (
    <div className="toast" role="alert">
      <div className="mb-1 flex items-center gap-2 text-[10px] text-alert">
        <span className="animate-pulse">■ 重大事件</span>
        <CategoryTag c={props.ev.category} />
        <button className="ml-auto text-cyan-dim" onClick={props.onClose}>✕</button>
      </div>
      <button className="text-left text-[13px] text-[#effdff]" onClick={props.onOpen}>{props.ev.title}</button>
    </div>
  )
}
