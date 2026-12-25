import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { navigation, singleNodeTab } from './navigation'
import type { NavTab, NodeView } from './types'

type Route = { tab: NavTab; node: string; aggregate: string; zone?: string }
type Guard = (leave: () => void, cancel?: () => void) => void

function readRoute(): Route {
  const [name, query] = location.hash.slice(1).split('?')
  const tab = Object.hasOwn(navigation, name) ? (name as NavTab) : 'nodes'
  const params = new URLSearchParams(query)
  const node = params.get('node') || 'all'
  const aggregate = singleNodeTab(tab) ? params.get('from') || 'all' : node
  const zone = tab === 'dns' ? params.get('zone') || undefined : undefined
  return { tab, node, aggregate, zone }
}

function href({ tab, node, aggregate, zone }: Route) {
  const params = new URLSearchParams()
  if (node !== 'all') params.set('node', node)
  if (singleNodeTab(tab) && aggregate !== 'all') params.set('from', aggregate)
  if (zone) params.set('zone', zone)
  return '#' + tab + (params.toString() ? '?' + params : '')
}

export function useConsoleRoute(nodes: NodeView[], guard: Guard, closeOverlays: () => void) {
  const [route, setRoute] = useState(readRoute)
  const main = useRef<HTMLElement>(null)
  const index = useRef<number>(history.state?.index ?? 0)
  const [queries, setQueries] = useState<Record<string, string>>(() => history.state?.queries || {})
  const searchKey = route.zone ? 'dns/' + route.zone : route.tab
  const search = queries[searchKey] || ''
  const setSearch = (value: string) => setQueries((prev) => ({ ...prev, [searchKey]: value }))

  useLayoutEffect(() => {
    history.replaceState({ ...history.state, index: index.current, queries }, '', href(route))
  }, [route, queries])

  useLayoutEffect(() => {
    const panel = main.current
    if (!panel) return
    const top = history.state?.scroll || 0
    panel.scrollTop = top
    if (panel.scrollTop >= top || !panel.firstElementChild) return

    // The list may still be loading when a history entry becomes active.
    const observer = new ResizeObserver(() => {
      panel.scrollTop = top
      if (panel.scrollTop >= top) stop()
    })
    const timeout = window.setTimeout(stop, 10000)
    const events = ['wheel', 'touchstart', 'pointerdown', 'keydown']
    function stop() {
      observer.disconnect()
      window.clearTimeout(timeout)
      events.forEach((event) => window.removeEventListener(event, stop))
    }
    events.forEach((event) => window.addEventListener(event, stop, { passive: true }))
    observer.observe(panel.firstElementChild)
    return stop
  }, [route])

  // A single-server page gets one stable target. Polls never change an explicit choice.
  useEffect(() => {
    if (singleNodeTab(route.tab) && route.node === 'all' && nodes.length) {
      const node = (nodes.find((n) => n.online) || nodes[0]).id
      setRoute({ ...route, node })
    }
  }, [route, nodes])

  useEffect(() => {
    const back = (event: PopStateEvent) => {
      const target = readRoute()
      const nextIndex = event.state?.index ?? index.current
      if (href(target) === href(route)) return
      guard(
        () => {
          index.current = nextIndex
          closeOverlays()
          setRoute(target)
          setQueries(event.state?.queries || {})
        },
        () => {
          const offset = index.current - nextIndex
          if (offset) history.go(offset)
          else history.replaceState({ index: index.current, queries }, '', href(route))
        }
      )
    }
    window.addEventListener('popstate', back)
    return () => window.removeEventListener('popstate', back)
  }, [route, guard, closeOverlays, queries])

  const navigate = (tab: NavTab, selected?: string, zone?: string) => {
    const single = singleNodeTab(tab)
    const node = selected ?? (single ? route.node : route.aggregate)
    const next = { tab, node, aggregate: single ? route.aggregate : node, zone: tab === 'dns' ? zone : undefined }
    if (href(next) === href(route)) return
    guard(() => {
      history.replaceState({ ...history.state, scroll: main.current?.scrollTop }, '')
      history.pushState({ index: ++index.current, queries }, '', href(next))
      setRoute(next)
    })
  }
  return {
    activeTab: route.tab,
    selectedNodeId: route.node,
    zone: route.zone,
    navigate,
    search,
    setSearch,
    main,
  }
}
