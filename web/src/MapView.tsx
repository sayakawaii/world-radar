import { useEffect, useRef } from 'react'
import { geoGraticule10, geoNaturalEarth1, geoPath } from 'd3-geo'
import type { GeoProjection } from 'd3-geo'
import { feature, mesh } from 'topojson-client'
import type { GeometryCollection, Topology } from 'topojson-specification'
import type { FeatureCollection } from 'geojson'
import worldData from 'world-atlas/countries-110m.json'
import { CATEGORY, FLOW_COLOR, flowDirection } from './api'
import type { FlowArc, RadarEvent } from './api'

const world = worldData as unknown as Topology<{ countries: GeometryCollection }>
const ANTARCTICA = '010'

type Props = {
  events: RadarEvent[]
  arcs: FlowArc[]
  showFlows: boolean
  selectedId: number | null
  focus: { lat: number; lon: number; seq: number } | null
  compact: boolean
  now: number
  onSelectEvent: (id: number) => void
  onSelectArc: (arc: FlowArc) => void
}

type View = { k: number; x: number; y: number }

type Geo = {
  w: number
  h: number
  projection: GeoProjection
  land: Path2D
  borders: Path2D
  graticule: Path2D
  sphere: Path2D
}

type Marker = { ev: RadarEvent; bx: number; by: number }
type ArcGeom = { arc: FlowArc; ax: number; ay: number; bx: number; by: number }

function buildGeo(w: number, h: number): Geo {
  const countries = feature(world, world.objects.countries) as unknown as FeatureCollection
  const land: FeatureCollection = {
    type: 'FeatureCollection',
    features: countries.features.filter((f) => String(f.id) !== ANTARCTICA),
  }
  const projection = geoNaturalEarth1().fitExtent([[6, 6], [w - 6, h - 6]], land)
  const path = geoPath(projection)
  const borders = mesh(world, world.objects.countries, (a, b) => a !== b)
  return {
    w,
    h,
    projection,
    land: new Path2D(path(land) ?? ''),
    borders: new Path2D(path(borders) ?? ''),
    graticule: new Path2D(path(geoGraticule10()) ?? ''),
    sphere: new Path2D(path({ type: 'Sphere' }) ?? ''),
  }
}

// Events at the same spot (country centroids) are fanned out on a small
// spiral so they stay individually clickable.
function layoutMarkers(events: RadarEvent[], proj: GeoProjection): Marker[] {
  const groups = new Map<string, number>()
  const out: Marker[] = []
  const sorted = [...events].sort((a, b) => a.importance - b.importance || a.last_updated - b.last_updated)
  for (const ev of sorted) {
    if (!ev.has_geo) continue
    const p = proj([ev.lon, ev.lat])
    if (!p) continue
    const key = `${ev.lat.toFixed(1)},${ev.lon.toFixed(1)}`
    const i = groups.get(key) ?? 0
    groups.set(key, i + 1)
    const r = i === 0 ? 0 : 2.2 * Math.sqrt(i)
    const a = i * 2.39996
    out.push({ ev, bx: p[0] + Math.cos(a) * r, by: p[1] + Math.sin(a) * r })
  }
  return out
}

function arcControl(ax: number, ay: number, bx: number, by: number) {
  const mx = (ax + bx) / 2
  const my = (ay + by) / 2
  const dx = bx - ax
  const dy = by - ay
  const d = Math.hypot(dx, dy) || 1
  let nx = -dy / d
  let ny = dx / d
  if (ny > 0) {
    nx = -nx
    ny = -ny
  }
  const bend = Math.min(d * 0.32, 160)
  return { cx: mx + nx * bend, cy: my + ny * bend }
}

function bezier(t: number, a: number, c: number, b: number) {
  const u = 1 - t
  return u * u * a + 2 * u * t * c + t * t * b
}

function arcWidth(usd: number) {
  return Math.max(1, Math.min(6, (Math.log10(Math.max(usd, 1e6)) - 7) * 1.4 + 1))
}

export default function MapView(props: Props) {
  const wrapRef = useRef<HTMLDivElement>(null)
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const geoRef = useRef<Geo | null>(null)
  const viewRef = useRef<View>({ k: 1, x: 0, y: 0 })
  const propsRef = useRef(props)
  const markersRef = useRef<Marker[]>([])
  const arcsRef = useRef<ArcGeom[]>([])
  const hoverRef = useRef<number | null>(null)
  const animRef = useRef<{ from: View; to: View; start: number } | null>(null)
  propsRef.current = props

  const rebuildLayers = () => {
    const g = geoRef.current
    if (!g) return
    markersRef.current = layoutMarkers(propsRef.current.events, g.projection)
    arcsRef.current = propsRef.current.arcs.flatMap((arc) => {
      const a = g.projection([arc.from_lon, arc.from_lat])
      const b = g.projection([arc.to_lon, arc.to_lat])
      return a && b ? [{ arc, ax: a[0], ay: a[1], bx: b[0], by: b[1] }] : []
    })
  }

  useEffect(rebuildLayers, [props.events, props.arcs])

  // Size, projection and the render loop.
  useEffect(() => {
    const wrap = wrapRef.current!
    const canvas = canvasRef.current!
    const ctx = canvas.getContext('2d')!
    let raf = 0
    let last = 0

    const resize = () => {
      const r = wrap.getBoundingClientRect()
      const dpr = Math.min(window.devicePixelRatio || 1, 2)
      canvas.width = Math.max(1, Math.round(r.width * dpr))
      canvas.height = Math.max(1, Math.round(r.height * dpr))
      canvas.style.width = `${r.width}px`
      canvas.style.height = `${r.height}px`
      geoRef.current = buildGeo(r.width, r.height)
      viewRef.current = clampView({ ...viewRef.current }, r.width, r.height)
      rebuildLayers()
    }
    const ro = new ResizeObserver(resize)
    ro.observe(wrap)
    resize()

    const frame = (t: number) => {
      raf = requestAnimationFrame(frame)
      if (document.hidden || t - last < 33) return
      last = t
      const anim = animRef.current
      if (anim) {
        const p = Math.min(1, (t - anim.start) / 550)
        const e = 1 - Math.pow(1 - p, 3)
        viewRef.current = {
          k: anim.from.k + (anim.to.k - anim.from.k) * e,
          x: anim.from.x + (anim.to.x - anim.from.x) * e,
          y: anim.from.y + (anim.to.y - anim.from.y) * e,
        }
        if (p >= 1) animRef.current = null
      }
      draw(ctx, t)
    }
    raf = requestAnimationFrame(frame)
    return () => {
      cancelAnimationFrame(raf)
      ro.disconnect()
    }
  }, [])

  // Fly to a selected event.
  useEffect(() => {
    const f = props.focus
    const g = geoRef.current
    if (!f || !g) return
    const p = g.projection([f.lon, f.lat])
    if (!p) return
    const cur = viewRef.current
    const k = Math.max(cur.k, props.compact ? 2.4 : 2)
    const to = clampView({ k, x: g.w / 2 - p[0] * k, y: g.h / 2 - p[1] * k }, g.w, g.h)
    animRef.current = { from: { ...cur }, to, start: performance.now() }
  }, [props.focus?.seq])

  function draw(ctx: CanvasRenderingContext2D, t: number) {
    const g = geoRef.current
    if (!g) return
    const { k, x, y } = viewRef.current
    const dpr = ctx.canvas.width / g.w
    const P = propsRef.current

    ctx.setTransform(1, 0, 0, 1, 0, 0)
    ctx.fillStyle = '#02070b'
    ctx.fillRect(0, 0, ctx.canvas.width, ctx.canvas.height)

    // Base map in projected coordinates.
    ctx.setTransform(dpr * k, 0, 0, dpr * k, dpr * x, dpr * y)
    ctx.fillStyle = '#030d14'
    ctx.fill(g.sphere)
    ctx.lineWidth = 0.5 / k
    ctx.strokeStyle = 'rgba(34,228,255,0.07)'
    ctx.stroke(g.graticule)
    ctx.fillStyle = '#062431'
    ctx.fill(g.land)
    ctx.lineWidth = 2.2 / k
    ctx.strokeStyle = 'rgba(34,228,255,0.10)'
    ctx.stroke(g.land)
    ctx.lineWidth = 0.7 / k
    ctx.strokeStyle = 'rgba(34,228,255,0.55)'
    ctx.stroke(g.land)
    ctx.lineWidth = 0.4 / k
    ctx.strokeStyle = 'rgba(34,228,255,0.22)'
    ctx.stroke(g.borders)

    // Everything else in screen pixels so sizes stay constant when zoomed.
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    const sx = (bx: number) => bx * k + x
    const sy = (by: number) => by * k + y

    // Scan band sweeping down the map.
    const band = ((t / 6000) % 1) * (g.h + 120) - 60
    const grad = ctx.createLinearGradient(0, band - 40, 0, band + 4)
    grad.addColorStop(0, 'rgba(34,228,255,0)')
    grad.addColorStop(1, 'rgba(34,228,255,0.07)')
    ctx.fillStyle = grad
    ctx.fillRect(0, band - 40, g.w, 44)

    if (P.showFlows) drawArcs(ctx, t, sx, sy, P.now)
    drawMarkers(ctx, t, sx, sy, P)
  }

  function drawArcs(
    ctx: CanvasRenderingContext2D,
    t: number,
    sx: (v: number) => number,
    sy: (v: number) => number,
    now: number,
  ) {
    for (const a of arcsRef.current) {
      const ax = sx(a.ax), ay = sy(a.ay), bx = sx(a.bx), by = sy(a.by)
      const { cx, cy } = arcControl(ax, ay, bx, by)
      const color = FLOW_COLOR[flowDirection(a.arc.from, a.arc.to)]
      const age = Math.max(0, now - a.arc.latest)
      const alpha = 1 - Math.min(age / 86400, 1) * 0.65
      const w = arcWidth(a.arc.amount_usd)
      ctx.globalAlpha = alpha * 0.35
      ctx.strokeStyle = color
      ctx.lineWidth = w + 3
      ctx.beginPath()
      ctx.moveTo(ax, ay)
      ctx.quadraticCurveTo(cx, cy, bx, by)
      ctx.stroke()
      ctx.globalAlpha = alpha * 0.9
      ctx.lineWidth = Math.max(1, w * 0.5)
      ctx.stroke()
      // Particles travelling from source to destination.
      ctx.fillStyle = color
      const n = 3
      for (let i = 0; i < n; i++) {
        const p = ((t / 2600) + i / n) % 1
        const px = bezier(p, ax, cx, bx)
        const py = bezier(p, ay, cy, by)
        ctx.globalAlpha = alpha
        ctx.beginPath()
        ctx.arc(px, py, Math.max(1.6, w * 0.55), 0, Math.PI * 2)
        ctx.fill()
      }
      // Destination ring.
      const ring = (t / 1600) % 1
      ctx.globalAlpha = alpha * (1 - ring)
      ctx.lineWidth = 1.2
      ctx.beginPath()
      ctx.arc(bx, by, 3 + ring * 10, 0, Math.PI * 2)
      ctx.stroke()
    }
    ctx.globalAlpha = 1
  }

  function drawMarkers(
    ctx: CanvasRenderingContext2D,
    t: number,
    sx: (v: number) => number,
    sy: (v: number) => number,
    P: Props,
  ) {
    const hovered = hoverRef.current
    let labelled: Marker[] = []
    for (const m of markersRef.current) {
      const ev = m.ev
      const px = sx(m.bx), py = sy(m.by)
      if (px < -20 || py < -20 || px > (geoRef.current!.w + 20) || py > (geoRef.current!.h + 20)) continue
      const color = CATEGORY[ev.category]?.color ?? '#7f9aa6'
      const r = 1.6 + ev.importance * 1.05
      const fresh = P.now - ev.first_seen < 1800
      ctx.fillStyle = color
      ctx.globalAlpha = 0.22
      ctx.beginPath()
      ctx.arc(px, py, r * 2.2, 0, Math.PI * 2)
      ctx.fill()
      ctx.globalAlpha = 1
      ctx.beginPath()
      ctx.arc(px, py, r, 0, Math.PI * 2)
      ctx.fill()
      if (ev.importance >= 4 || fresh) {
        const period = ev.importance >= 5 ? 1400 : 2200
        const phase = ((t + ev.id * 211) % period) / period
        ctx.strokeStyle = color
        ctx.globalAlpha = (1 - phase) * 0.9
        ctx.lineWidth = 1.3
        ctx.beginPath()
        ctx.arc(px, py, r + phase * (ev.importance >= 5 ? 22 : 14), 0, Math.PI * 2)
        ctx.stroke()
        ctx.globalAlpha = 1
      }
      if (ev.id === P.selectedId || ev.id === hovered || (!P.compact && ev.importance >= 5)) {
        labelled.push(m)
      }
    }
    labelled = labelled.slice(-8)
    ctx.font = '11px "JetBrains Mono", Menlo, Consolas, "PingFang SC", monospace'
    ctx.textBaseline = 'middle'
    for (const m of labelled) {
      const ev = m.ev
      const px = sx(m.bx), py = sy(m.by)
      const selected = ev.id === P.selectedId
      const color = CATEGORY[ev.category]?.color ?? '#7f9aa6'
      if (selected) drawBrackets(ctx, px, py, 12, color)
      const text = ev.title.length > 18 ? ev.title.slice(0, 18) + '…' : ev.title
      const tw = ctx.measureText(text).width
      const w = geoRef.current!.w
      const right = px + tw + 22 < w
      const lx = Math.max(6, Math.min(w - tw - 8, right ? px + 12 : px - 12 - tw))
      ctx.fillStyle = 'rgba(2,7,11,0.82)'
      ctx.fillRect(lx - 4, py - 9, tw + 8, 18)
      ctx.strokeStyle = color
      ctx.globalAlpha = 0.6
      ctx.lineWidth = 1
      ctx.strokeRect(lx - 4, py - 9, tw + 8, 18)
      ctx.globalAlpha = 1
      ctx.fillStyle = selected ? '#ffffff' : '#cdeff5'
      ctx.fillText(text, lx, py + 0.5)
    }
  }

  function drawBrackets(ctx: CanvasRenderingContext2D, x: number, y: number, s: number, color: string) {
    ctx.strokeStyle = color
    ctx.lineWidth = 1.5
    const l = 5
    ctx.beginPath()
    for (const [dx, dy] of [[-1, -1], [1, -1], [1, 1], [-1, 1]]) {
      ctx.moveTo(x + dx * s, y + dy * s - dy * l)
      ctx.lineTo(x + dx * s, y + dy * s)
      ctx.lineTo(x + dx * s - dx * l, y + dy * s)
    }
    ctx.stroke()
  }

  // ---- interaction

  const pointers = useRef(new Map<number, { x: number; y: number }>())
  const gesture = useRef<{ moved: number; dist: number } | null>(null)

  const localPoint = (e: { clientX: number; clientY: number }) => {
    const r = canvasRef.current!.getBoundingClientRect()
    return { x: e.clientX - r.left, y: e.clientY - r.top }
  }

  const hit = (px: number, py: number) => {
    const { k, x, y } = viewRef.current
    let best: Marker | null = null
    let bestD = propsRef.current.compact ? 16 : 11
    for (const m of markersRef.current) {
      const d = Math.hypot(m.bx * k + x - px, m.by * k + y - py)
      if (d < bestD || (best && d <= bestD + 2 && m.ev.importance > best.ev.importance)) {
        best = m
        bestD = Math.min(d, bestD)
      }
    }
    if (best) return { event: best.ev, arc: null }
    if (propsRef.current.showFlows) {
      for (const a of arcsRef.current) {
        const ax = a.ax * k + x, ay = a.ay * k + y, bx = a.bx * k + x, by = a.by * k + y
        const { cx, cy } = arcControl(ax, ay, bx, by)
        for (let i = 0; i <= 40; i++) {
          const s = i / 40
          if (Math.hypot(bezier(s, ax, cx, bx) - px, bezier(s, ay, cy, by) - py) < 8) {
            return { event: null, arc: a.arc }
          }
        }
      }
    }
    return { event: null, arc: null }
  }

  const zoomAt = (px: number, py: number, factor: number) => {
    const g = geoRef.current
    if (!g) return
    const v = viewRef.current
    const k = Math.max(1, Math.min(10, v.k * factor))
    const f = k / v.k
    viewRef.current = clampView({ k, x: px - (px - v.x) * f, y: py - (py - v.y) * f }, g.w, g.h)
    animRef.current = null
  }

  const onWheel = (e: React.WheelEvent) => {
    const p = localPoint(e)
    zoomAt(p.x, p.y, Math.exp(-e.deltaY * 0.0015))
  }

  const onPointerDown = (e: React.PointerEvent) => {
    canvasRef.current!.setPointerCapture(e.pointerId)
    pointers.current.set(e.pointerId, localPoint(e))
    const pts = [...pointers.current.values()]
    gesture.current = {
      moved: gesture.current && pts.length > 1 ? 10 : 0,
      dist: pts.length > 1 ? Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y) : 0,
    }
  }

  const onPointerMove = (e: React.PointerEvent) => {
    const p = localPoint(e)
    const prev = pointers.current.get(e.pointerId)
    if (!prev) {
      if (e.pointerType === 'mouse') {
        const h = hit(p.x, p.y)
        hoverRef.current = h.event?.id ?? null
        canvasRef.current!.style.cursor = h.event || h.arc ? 'pointer' : 'grab'
      }
      return
    }
    pointers.current.set(e.pointerId, p)
    const g = gesture.current!
    const pts = [...pointers.current.values()]
    if (pts.length === 2) {
      const d = Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y)
      if (g.dist > 0) zoomAt((pts[0].x + pts[1].x) / 2, (pts[0].y + pts[1].y) / 2, d / g.dist)
      g.dist = d
      g.moved += 10
      return
    }
    const dx = p.x - prev.x, dy = p.y - prev.y
    g.moved += Math.abs(dx) + Math.abs(dy)
    const geo = geoRef.current
    if (!geo) return
    const v = viewRef.current
    viewRef.current = clampView({ k: v.k, x: v.x + dx, y: v.y + dy }, geo.w, geo.h)
    animRef.current = null
  }

  const onPointerUp = (e: React.PointerEvent) => {
    const g = gesture.current
    const wasTap = pointers.current.size === 1 && g && g.moved < 6
    pointers.current.delete(e.pointerId)
    if (pointers.current.size === 0) gesture.current = null
    if (!wasTap) return
    const p = localPoint(e)
    const h = hit(p.x, p.y)
    if (h.event) propsRef.current.onSelectEvent(h.event.id)
    else if (h.arc) propsRef.current.onSelectArc(h.arc)
  }

  const reset = () => {
    animRef.current = { from: { ...viewRef.current }, to: { k: 1, x: 0, y: 0 }, start: performance.now() }
  }
  const zoomButton = (f: number) => {
    const g = geoRef.current
    if (g) zoomAt(g.w / 2, g.h / 2, f)
  }

  return (
    <div ref={wrapRef} className="relative h-full w-full overflow-hidden">
      <canvas
        ref={canvasRef}
        className="block touch-none select-none"
        onWheel={onWheel}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
        onPointerLeave={() => (hoverRef.current = null)}
      />
      <div className="absolute right-2 top-2 flex flex-col gap-1">
        <button className="map-btn" onClick={() => zoomButton(1.6)} aria-label="放大">+</button>
        <button className="map-btn" onClick={() => zoomButton(1 / 1.6)} aria-label="缩小">−</button>
        <button className="map-btn text-[10px]" onClick={reset} aria-label="复位">⌂</button>
      </div>
    </div>
  )
}

function clampView(v: View, w: number, h: number): View {
  const k = Math.max(1, v.k)
  return {
    k,
    x: Math.min(0, Math.max(w - w * k, v.x)),
    y: Math.min(0, Math.max(h - h * k, v.y)),
  }
}
