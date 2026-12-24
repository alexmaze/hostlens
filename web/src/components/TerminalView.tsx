import { FitAddon } from '@xterm/addon-fit'
import { Unicode11Addon } from '@xterm/addon-unicode11'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { WebglAddon } from '@xterm/addon-webgl'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { forwardRef, useEffect, useImperativeHandle, useRef } from 'react'
import { api } from '../api'
import { ensureGrant } from '../StepUp'
import type { TerminalStatus, TerminalTab } from '../types'

export interface TerminalViewHandle {
  sendInput: (data: string) => void
  focus: () => void
  fit: () => void
}

interface Props {
  tab: TerminalTab
  active: boolean
  fontSize: number
  ctrlModifier: boolean
  onConsumeCtrl: () => void
  onStatusChange: (tabId: string, status: TerminalStatus, detail?: string) => void
}

const DARK_TERMINAL_THEME = {
  background: '#0d1117',
  foreground: '#e6edf3',
  cursor: '#58a6ff',
  cursorAccent: '#0d1117',
  selectionBackground: 'rgba(56, 139, 253, 0.35)',
  black: '#484f58',
  red: '#ff7b72',
  green: '#3fb950',
  yellow: '#d29922',
  blue: '#58a6ff',
  magenta: '#bc8cff',
  cyan: '#39c5cf',
  white: '#b1bac4',
  brightBlack: '#6e7681',
  brightRed: '#ffa198',
  brightGreen: '#56d364',
  brightYellow: '#e3b341',
  brightBlue: '#79c0ff',
  brightMagenta: '#d2a8ff',
  brightCyan: '#56d4dd',
  brightWhite: '#f0f6fc',
}

function applyCtrlModifier(data: string): string {
  if (data.length !== 1) return data
  const code = data.toUpperCase().charCodeAt(0)
  // A-Z -> 1..26
  if (code >= 65 && code <= 90) {
    return String.fromCharCode(code - 64)
  }
  return data
}

export const TerminalView = forwardRef<TerminalViewHandle, Props>(function TerminalView(
  { tab, active, fontSize, ctrlModifier, onConsumeCtrl, onStatusChange },
  ref
) {
  const containerRef = useRef<HTMLDivElement | null>(null)
  const termRef = useRef<Terminal | null>(null)
  const fitRef = useRef<FitAddon | null>(null)
  const wsRef = useRef<WebSocket | null>(null)
  const encoderRef = useRef<TextEncoder | null>(null)
  const ctrlModRef = useRef(ctrlModifier)
  const onConsumeCtrlRef = useRef(onConsumeCtrl)
  const onStatusChangeRef = useRef(onStatusChange)

  ctrlModRef.current = ctrlModifier
  onConsumeCtrlRef.current = onConsumeCtrl
  onStatusChangeRef.current = onStatusChange

  const sendBinary = (text: string) => {
    const ws = wsRef.current
    if (!ws || ws.readyState !== WebSocket.OPEN) return
    if (!encoderRef.current) encoderRef.current = new TextEncoder()
    ws.send(encoderRef.current.encode(text))
  }

  const sendResize = () => {
    const term = termRef.current
    const ws = wsRef.current
    if (!term || !ws || ws.readyState !== WebSocket.OPEN) return
    ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }))
  }

  const doFit = () => {
    const el = containerRef.current
    const fit = fitRef.current
    if (!el || !fit || el.clientWidth === 0 || el.clientHeight === 0) return
    try {
      fit.fit()
      sendResize()
    } catch {
      // ignore layout race
    }
  }

  useImperativeHandle(ref, () => ({
    sendInput: (data: string) => {
      sendBinary(data)
      termRef.current?.focus()
    },
    focus: () => {
      termRef.current?.focus()
    },
    fit: () => {
      doFit()
    },
  }))

  // Initialize xterm instance once per tab mount
  useEffect(() => {
    const el = containerRef.current
    if (!el) return

    const term = new Terminal({
      fontSize,
      fontFamily:
        '"JetBrainsMono Nerd Font", "MesloLGS NF", "FiraCode Nerd Font", "Hack Nerd Font", "CaskaydiaCove Nerd Font", "SF Mono", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", "Symbols Nerd Font Mono", monospace',
      lineHeight: 1.22,
      cursorBlink: true,
      cursorStyle: 'block',
      scrollback: 5000,
      theme: DARK_TERMINAL_THEME,
      allowProposedApi: true,
    })
    const fitAddon = new FitAddon()
    const webLinksAddon = new WebLinksAddon()
    const unicode11Addon = new Unicode11Addon()
    term.loadAddon(fitAddon)
    term.loadAddon(webLinksAddon)
    term.loadAddon(unicode11Addon)
    term.unicode.activeVersion = '11'
    term.open(el)

    // Enable WebGL renderer for smooth full-screen TUI apps (tuios/htop/vim), falling back to DOM on context loss
    let webglAddon: WebglAddon | null = null
    try {
      webglAddon = new WebglAddon()
      webglAddon.onContextLoss(() => {
        webglAddon?.dispose()
        webglAddon = null
      })
      term.loadAddon(webglAddon)
    } catch {
      webglAddon = null
    }

    // Ensure embedded Nerd Font symbol fallback is loaded, then repaint terminal
    if (typeof document !== 'undefined' && document.fonts) {
      document.fonts
        .load(`${fontSize}px "Symbols Nerd Font Mono"`)
        .then(() => {
          if (termRef.current === term) {
            doFit()
            term.refresh(0, Math.max(0, term.rows - 1))
          }
        })
        .catch(() => {
          // ignore font load errors
        })
    }

    termRef.current = term
    fitRef.current = fitAddon

    const dataDisposable = term.onData((data) => {
      let out = data
      if (ctrlModRef.current) {
        out = applyCtrlModifier(data)
        onConsumeCtrlRef.current()
      }
      sendBinary(out)
    })

    const resizeObserver = new ResizeObserver(() => {
      requestAnimationFrame(() => doFit())
    })
    resizeObserver.observe(el)

    requestAnimationFrame(() => doFit())

    return () => {
      resizeObserver.disconnect()
      dataDisposable.dispose()
      term.dispose()
      termRef.current = null
      fitRef.current = null
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab.id])

  // Manage WebSocket lifecycle (re-runs on reconnectSeq or shell change)
  useEffect(() => {
    const term = termRef.current
    if (!term) return

    if (tab.reconnectSeq > 0) {
      term.writeln('\r\n\x1b[90m--- 正在重新连接... ---\x1b[0m')
    }
    onStatusChangeRef.current(tab.id, 'connecting')

    // Fit before connecting so initial cols/rows are accurate
    if (containerRef.current && containerRef.current.clientWidth > 0) {
      try {
        fitRef.current?.fit()
      } catch {
        // ignore
      }
    }

    const url = api.terminalWSUrl({
      nodeId: tab.nodeId,
      kind: tab.kind,
      containerId: tab.containerId,
      cwd: tab.cwd,
      shell: tab.shell,
      cols: term.cols || 80,
      rows: term.rows || 24,
    })

    let closedByCleanup = false
    let socket: WebSocket | undefined
    void ensureGrant('terminal', tab.nodeId).then(() => {
      if (closedByCleanup) return
      const ws = new WebSocket(url)
      socket = ws
      ws.binaryType = 'arraybuffer'
      wsRef.current = ws

      let gotServerError = false


      ws.onopen = () => {
        // Wait for {"type":"ready"} before marking fully connected
      }

      ws.onmessage = (ev) => {
        if (ev.data instanceof ArrayBuffer) {
          term.write(new Uint8Array(ev.data))
          return
        }
        if (typeof ev.data === 'string') {
          try {
            const msg = JSON.parse(ev.data) as {
              type?: string
              message?: string
              reason?: string
            }
            if (msg.type === 'ready') {
              onStatusChangeRef.current(tab.id, 'connected')
              requestAnimationFrame(() => {
                doFit()
                if (active) term.focus()
              })
            } else if (msg.type === 'error') {
              gotServerError = true
              const detail = msg.message || '连接终端失败'
              term.writeln(`\r\n\x1b[31m[错误] ${detail}\x1b[0m`)
              onStatusChangeRef.current(tab.id, 'error', detail)
            } else if (msg.type === 'exit') {
              gotServerError = true
              const detail = msg.reason || '终端会话已结束'
              term.writeln(`\r\n\x1b[33m[${detail}]\x1b[0m`)
              onStatusChangeRef.current(tab.id, 'closed', detail)
            }
          } catch {
            // ignore non-json
          }
        }
      }

      ws.onerror = () => {
        if (!closedByCleanup && !gotServerError) {
          onStatusChangeRef.current(tab.id, 'error', 'WebSocket 连接失败')
        }
      }

      ws.onclose = (ev) => {
        if (wsRef.current === ws) {
          wsRef.current = null
        }
        if (closedByCleanup || gotServerError) return
        const detail = ev.code === 1000 ? '连接已关闭' : `连接已断开 (code ${ev.code})`
        term.writeln(`\r\n\x1b[90m[${detail}]\x1b[0m`)
        onStatusChangeRef.current(tab.id, 'closed', detail)
      }

    }).catch(err => {
      if (!closedByCleanup) onStatusChangeRef.current(tab.id, 'error', String(err))
    })

    return () => {
      closedByCleanup = true
      const ws = socket
      if (!ws) return
      if (wsRef.current === ws) {
        wsRef.current = null
      }
      if (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING) {
        ws.close(1000, 'tab closed')
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab.id, tab.reconnectSeq, tab.shell])

  // Update font size dynamically
  useEffect(() => {
    const term = termRef.current
    if (!term) return
    if (term.options.fontSize !== fontSize) {
      term.options.fontSize = fontSize
      requestAnimationFrame(() => doFit())
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [fontSize])

  // Refit & focus when tab becomes visible
  useEffect(() => {
    if (!active) return
    const timer = window.setTimeout(() => {
      doFit()
      termRef.current?.focus()
    }, 30)
    return () => window.clearTimeout(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active])

  return (
    <div
      ref={containerRef}
      className="h-full w-full overflow-hidden bg-[#0d1117] px-2 py-1.5"
      onClick={() => termRef.current?.focus()}
    />
  )
})
