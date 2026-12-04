export type Category = 'conflict' | 'macro' | 'markets' | 'energy' | 'tech' | 'policy' | 'disaster' | 'other'

export interface Flow {
  id: number
  event_id: number
  amount_usd: number
  from: string
  to: string
  type: string
  label: string
  created_at: number
  from_lat: number
  from_lon: number
  to_lat: number
  to_lon: number
  title?: string
}

export interface Item {
  id: number
  source_id: string
  source_name: string
  url: string
  title: string
  published_at: number
}

export interface RadarEvent {
  id: number
  title: string
  summary: string
  category: Category
  importance: number
  relevance: number
  rel?: Record<string, number>
  country: string
  city: string
  lat: number
  lon: number
  has_geo: boolean
  market_impact: string
  mechanism: string
  nature: 'fact' | 'opinion'
  first_seen: number
  last_updated: number
  item_count: number
  flow?: Flow
  items?: Item[]
  sources?: string[]
}

export interface FlowArc {
  from: string
  to: string
  from_lat: number
  from_lon: number
  to_lat: number
  to_lon: number
  amount_usd: number
  latest: number
  flows: Flow[]
}

export interface Quote {
  symbol: string
  name: string
  price: number
  change_pct: number
  updated_at: number
}

export interface Stats {
  stats: {
    events_24h: number
    important_24h: number
    items_24h: number
    pending: number
    tokens_today: number
    pushes_today: number
  }
  sources_ok: number
  sources_total: number
  viewers: number
  token_cap: number
  push_cap: number
  server_time: number
}

async function get<T>(path: string): Promise<T> {
  const r = await fetch(path)
  if (!r.ok) throw new Error(`${path}: ${r.status}`)
  return r.json() as Promise<T>
}

export interface User {
  id: string
  name: string
}

export const api = {
  events: (min: number) => get<RadarEvent[]>(`/api/events?hours=48&min=${min}&limit=300`),
  event: (id: number) => get<RadarEvent>(`/api/events/${id}`),
  arcs: (limit: number) => get<FlowArc[]>(`/api/flows?hours=24&limit=${limit}`),
  flows: () => get<Flow[]>(`/api/flows?hours=72&merge=0`),
  markets: () => get<Quote[]>('/api/markets'),
  stats: (user: string) => get<Stats>(`/api/stats?u=${encodeURIComponent(user)}`),
  users: () => get<User[]>('/api/users'),
}

// relOf is the event's relevance to a user; events from before per-user
// scoring only carry the primary user's.
export const relOf = (ev: RadarEvent, user: string) => ev.rel?.[user] ?? 0

export const CATEGORY: Record<Category, { zh: string; color: string }> = {
  conflict: { zh: '局势', color: '#ff3b5c' },
  macro: { zh: '宏观', color: '#ffb020' },
  markets: { zh: '资本', color: '#39ff88' },
  energy: { zh: '能源', color: '#ff7a1a' },
  tech: { zh: '科技', color: '#22e4ff' },
  policy: { zh: '政策', color: '#b98cff' },
  disaster: { zh: '灾害', color: '#ff4fd8' },
  other: { zh: '其他', color: '#7f9aa6' },
}

export const FLOW_TYPE: Record<string, string> = {
  investment: '投资并购',
  southbound: '南向资金',
  fund_flow: '基金资金流',
  financing: '融资/IPO',
  aid: '援助贷款',
}

export const COUNTRY_ZH: Record<string, string> = {
  US: '美国', CN: '中国', HK: '香港', TW: '台湾', JP: '日本', KR: '韩国', GB: '英国', DE: '德国', FR: '法国',
  EU: '欧盟', RU: '俄罗斯', UA: '乌克兰', IN: '印度', SA: '沙特', AE: '阿联酋', QA: '卡塔尔', SG: '新加坡',
  IL: '以色列', IR: '伊朗', TR: '土耳其', BR: '巴西', CA: '加拿大', AU: '澳大利亚', CH: '瑞士', NL: '荷兰',
  IT: '意大利', ES: '西班牙', MX: '墨西哥', ID: '印尼', VN: '越南', MY: '马来西亚', TH: '泰国', PH: '菲律宾',
  KP: '朝鲜', PK: '巴基斯坦', EG: '埃及', ZA: '南非', NG: '尼日利亚', AR: '阿根廷', SE: '瑞典', NO: '挪威',
  PL: '波兰', KW: '科威特', IE: '爱尔兰', LU: '卢森堡', MO: '澳门',
}

export const countryName = (c: string) => COUNTRY_ZH[c] ?? c

// Money into mainland China or Hong Kong is "inflow" from the reader's point
// of view, money leaving them is "outflow"; everything else is neutral.
export function flowDirection(from: string, to: string): 'in' | 'out' | 'other' {
  const home = (c: string) => c === 'CN' || c === 'HK'
  if (home(to) && !home(from)) return 'in'
  if (home(from) && !home(to)) return 'out'
  return 'other'
}

export const FLOW_COLOR = { in: '#39ff88', out: '#ffb020', other: '#22e4ff' }

export function formatUSD(v: number): string {
  if (v >= 1e12) return `$${(v / 1e12).toFixed(2)}T`
  if (v >= 1e9) return `$${(v / 1e9).toFixed(v >= 1e10 ? 0 : 1)}B`
  if (v >= 1e6) return `$${(v / 1e6).toFixed(0)}M`
  return `$${Math.round(v / 1e3)}K`
}

export function ago(ts: number, now: number): string {
  const s = Math.max(0, now - ts)
  if (s < 60) return '刚刚'
  if (s < 3600) return `${Math.floor(s / 60)} 分钟前`
  if (s < 86400) return `${Math.floor(s / 3600)} 小时前`
  return `${Math.floor(s / 86400)} 天前`
}

export function clock(ts: number, tz: string): string {
  return new Date(ts * 1000).toLocaleTimeString('zh-CN', { hour12: false, timeZone: tz })
}
