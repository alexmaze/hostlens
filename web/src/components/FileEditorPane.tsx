import { useCallback, useEffect, useRef, useState } from 'react'
import {
  AlertTriangle,
  ArrowDownToLine,
  ArrowUpToLine,
  Check,
  Download,
  FileCode2,
  FileImage,
  Loader2,
  PanelLeftClose,
  Save,
  ShieldAlert,
  X,
} from 'lucide-react'
import { api, formatBytes } from '../api'
import type { FileEntry, FileReadResult } from '../types'

const MONACO_CDNS = [
  'https://registry.npmmirror.com/monaco-editor/0.52.2/files/min/vs',
  'https://cdn.jsdelivr.net/npm/monaco-editor@0.52.2/min/vs',
]

export const TEXT_CONFIRM_BYTES = 1 * 1024 * 1024 // 1 MB
export const TEXT_HARD_LIMIT_BYTES = 10 * 1024 * 1024 // 10 MB
export const MEDIA_CONFIRM_BYTES = 20 * 1024 * 1024 // 20 MB

export type EditorTabState =
  | 'confirm_large'
  | 'too_large'
  | 'confirm_media'
  | 'loading'
  | 'ready'
  | 'error'

export interface EditorTab {
  entry: FileEntry
  state: EditorTabState
  fileData?: FileReadResult
  content: string
  savedContent: string
  error?: string
  mediaAllowed?: boolean
}

export function isImageFile(name: string): boolean {
  return /\.(png|jpe?g|gif|webp|bmp|ico|svg)$/i.test(name)
}

export function isPdfFile(name: string): boolean {
  return /\.pdf$/i.test(name)
}

interface MonacoModel {
  getValue: () => string
}

interface MonacoEditorInstance {
  getValue: () => string
  setValue: (val: string) => void
  getModel: () => MonacoModel | null
  updateOptions: (opts: Record<string, unknown>) => void
  onDidChangeModelContent: (cb: () => void) => { dispose: () => void }
  addCommand: (keybinding: number, handler: () => void) => void
  layout: () => void
  dispose: () => void
}

interface MonacoGlobal {
  editor: {
    create: (el: HTMLElement, opts: Record<string, unknown>) => MonacoEditorInstance
    setTheme: (theme: string) => void
    setModelLanguage: (model: MonacoModel, languageId: string) => void
  }
  KeyMod: { CtrlCmd: number }
  KeyCode: { KeyS: number }
}

declare global {
  interface Window {
    monaco?: MonacoGlobal
    require?: {
      config: (cfg: Record<string, unknown>) => void
      (deps: string[], cb: () => void, errCb?: (err: unknown) => void): void
    }
  }
}

let monacoLoadPromise: Promise<MonacoGlobal> | null = null

function loadScriptWithTimeout(src: string, timeoutMs: number): Promise<void> {
  return new Promise((resolve, reject) => {
    const script = document.createElement('script')
    script.src = src
    script.async = true
    const timer = window.setTimeout(() => {
      script.remove()
      reject(new Error(`CDN load timeout: ${src}`))
    }, timeoutMs)
    script.onload = () => {
      window.clearTimeout(timer)
      resolve()
    }
    script.onerror = () => {
      window.clearTimeout(timer)
      script.remove()
      reject(new Error(`CDN load error: ${src}`))
    }
    document.head.appendChild(script)
  })
}

async function loadMonacoFromCDN(): Promise<MonacoGlobal> {
  if (window.monaco) return window.monaco
  if (monacoLoadPromise) return monacoLoadPromise

  monacoLoadPromise = (async () => {
    let lastErr: unknown = null
    for (const base of MONACO_CDNS) {
      try {
        if (!window.require) {
          await loadScriptWithTimeout(`${base}/loader.js`, 6000)
        }
        const monaco = await new Promise<MonacoGlobal>((resolve, reject) => {
          const timer = window.setTimeout(
            () => reject(new Error(`Monaco init timeout: ${base}`)),
            8000
          )
          if (!window.require) {
            window.clearTimeout(timer)
            reject(new Error('AMD loader missing'))
            return
          }
          window.require.config({ paths: { vs: base } })
          window.require(
            ['vs/editor/editor.main'],
            () => {
              window.clearTimeout(timer)
              if (window.monaco) resolve(window.monaco)
              else reject(new Error('window.monaco missing'))
            },
            (err) => {
              window.clearTimeout(timer)
              reject(err)
            }
          )
        })
        return monaco
      } catch (e) {
        lastErr = e
      }
    }
    monacoLoadPromise = null
    throw lastErr || new Error('Monaco CDN 不可用')
  })()

  return monacoLoadPromise
}

function detectLanguage(filename: string): string {
  const lower = filename.toLowerCase()
  if (lower === 'dockerfile' || lower.startsWith('dockerfile.')) return 'dockerfile'
  if (lower === 'makefile' || lower === 'gnumakefile') return 'makefile'
  if (lower.endsWith('.yml') || lower.endsWith('.yaml')) return 'yaml'
  if (lower.endsWith('.json') || lower.endsWith('.jsonc')) return 'json'
  if (lower.endsWith('.ts') || lower.endsWith('.tsx')) return 'typescript'
  if (
    lower.endsWith('.js') ||
    lower.endsWith('.jsx') ||
    lower.endsWith('.mjs') ||
    lower.endsWith('.cjs')
  )
    return 'javascript'
  if (lower.endsWith('.go')) return 'go'
  if (lower.endsWith('.py')) return 'python'
  if (lower.endsWith('.rs')) return 'rust'
  if (lower.endsWith('.sh') || lower.endsWith('.bash') || lower.endsWith('.zsh')) return 'shell'
  if (lower.endsWith('.sql')) return 'sql'
  if (lower.endsWith('.md') || lower.endsWith('.markdown')) return 'markdown'
  if (lower.endsWith('.html') || lower.endsWith('.htm')) return 'html'
  if (lower.endsWith('.css') || lower.endsWith('.scss') || lower.endsWith('.less')) return 'css'
  if (lower.endsWith('.xml') || lower.endsWith('.svg')) return 'xml'
  if (
    lower.endsWith('.ini') ||
    lower.endsWith('.conf') ||
    lower.endsWith('.service') ||
    lower.endsWith('.env') ||
    lower.startsWith('.env')
  )
    return 'ini'
  if (lower.endsWith('.c') || lower.endsWith('.h')) return 'c'
  if (lower.endsWith('.cpp') || lower.endsWith('.hpp') || lower.endsWith('.cc')) return 'cpp'
  if (lower.endsWith('.java')) return 'java'
  if (lower.endsWith('.php')) return 'php'
  if (lower.endsWith('.rb')) return 'ruby'
  return 'plaintext'
}

interface FileEditorPaneProps {
  policyReadOnly: boolean
  nodeId: string
  tabs: EditorTab[]
  activePath: string
  dark: boolean
  onSelectTab: (path: string) => void
  onCloseTab: (path: string) => void
  onShowTable: () => void
  onLoadTabContent: (path: string, mode: 'full' | 'head' | 'tail') => void
  onAllowMedia: (path: string) => void
  onChangeContent: (path: string, value: string) => void
  onSavingChange: (busy: boolean) => void
  onMarkSaved: (path: string, savedContent: string) => void
  onSaved: () => void
}

export function FileEditorPane({
  policyReadOnly,
  nodeId,
  tabs,
  activePath,
  dark,
  onSelectTab,
  onCloseTab,
  onShowTable,
  onLoadTabContent,
  onAllowMedia,
  onChangeContent,
  onMarkSaved, onSavingChange,
  onSaved,
}: FileEditorPaneProps) {
  const activeTab = tabs.find((t) => t.entry.path === activePath) || tabs[0] || null
  const [saving, setSaving] = useState(false)
  const [saveNotice, setSaveNotice] = useState('')
  const [saveError, setSaveError] = useState('')
  const [monacoReady, setMonacoReady] = useState(false)
  const [fallbackTextarea, setFallbackTextarea] = useState(false)
  const [isCompact, setIsCompact] = useState(() =>
    typeof window !== 'undefined' ? window.innerWidth < 768 : false
  )

  useEffect(() => {
    const onResize = () => setIsCompact(window.innerWidth < 768)
    window.addEventListener('resize', onResize)
    return () => window.removeEventListener('resize', onResize)
  }, [])

  const containerRef = useRef<HTMLDivElement | null>(null)
  const editorRef = useRef<MonacoEditorInstance | null>(null)
  const suppressChangeRef = useRef(false)
  const activePathRef = useRef(activeTab?.entry.path || '')
  const saveFnRef = useRef<() => void>(() => {})

  activePathRef.current = activeTab?.entry.path || ''

  const isImg = activeTab ? isImageFile(activeTab.entry.name) : false
  const isPdf = activeTab ? isPdfFile(activeTab.entry.name) : false
  const showTextEditor =
    !!activeTab &&
    activeTab.state === 'ready' &&
    !isImg &&
    !isPdf &&
    !!activeTab.fileData &&
    !activeTab.fileData.is_binary

  const isReadOnly =
    policyReadOnly ||
    !activeTab?.fileData ||
    activeTab.fileData.truncated ||
    activeTab.fileData.preview_mode === 'head' ||
    activeTab.fileData.preview_mode === 'tail'

  const dirty = !!activeTab && activeTab.content !== activeTab.savedContent
  const canSave = showTextEditor && !isReadOnly

  // Reset save notices when switching active tab
  useEffect(() => {
    setSaveNotice('')
    setSaveError('')
  }, [activeTab?.entry.path])

  const handleSave = useCallback(async () => {
    if (!activeTab || !canSave || saving) return
    const latest = editorRef.current ? editorRef.current.getValue() : activeTab.content
    setSaving(true)
    onSavingChange(true)
    setSaveError('')
    setSaveNotice('')
    try {
      await api.filesWrite(nodeId, activeTab.entry.path, latest)
      onMarkSaved(activeTab.entry.path, latest)
      setSaveNotice('已保存')
      onSaved()
      window.setTimeout(() => setSaveNotice(''), 2500)
    } catch (e: unknown) {
      setSaveError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
      onSavingChange(false)
    }
  }, [activeTab, canSave, nodeId, onMarkSaved, onSaved, onSavingChange, saving])

  saveFnRef.current = handleSave

  // Mount/unmount Monaco Editor when text editor becomes visible
  useEffect(() => {
    if (!showTextEditor || fallbackTextarea) {
      if (editorRef.current) {
        editorRef.current.dispose()
        editorRef.current = null
        setMonacoReady(false)
      }
      return
    }
    if (editorRef.current) return

    let disposed = false
    loadMonacoFromCDN()
      .then((monaco) => {
        if (disposed || !containerRef.current || !activeTab) return
        const instance = monaco.editor.create(containerRef.current, {
          value: activeTab.content,
          language: detectLanguage(activeTab.entry.name),
          theme: dark ? 'vs-dark' : 'vs',
          readOnly: isReadOnly,
          automaticLayout: true,
          fontSize: isCompact ? 12 : 13,
          minimap: { enabled: !isCompact },
          scrollBeyondLastLine: false,
          wordWrap: isCompact ? 'on' : 'off',
          lineNumbersMinChars: isCompact ? 3 : 5,
          glyphMargin: !isCompact,
          folding: !isCompact,
          tabSize: 2,
        })
        instance.onDidChangeModelContent(() => {
          if (suppressChangeRef.current) return
          if (activePathRef.current) {
            onChangeContent(activePathRef.current, instance.getValue())
          }
        })
        instance.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, () => {
          saveFnRef.current()
        })
        editorRef.current = instance
        setMonacoReady(true)
      })
      .catch(() => {
        if (!disposed) setFallbackTextarea(true)
      })

    return () => {
      disposed = true
    }
  }, [showTextEditor, fallbackTextarea]) // eslint-disable-line react-hooks/exhaustive-deps

  // Cleanup Monaco on unmount
  useEffect(() => {
    return () => {
      if (editorRef.current) {
        editorRef.current.dispose()
        editorRef.current = null
      }
    }
  }, [])

  // Update Monaco layout options when switching between mobile and desktop widths
  useEffect(() => {
    if (!monacoReady || !editorRef.current) return
    editorRef.current.updateOptions({
      fontSize: isCompact ? 12 : 13,
      minimap: { enabled: !isCompact },
      wordWrap: isCompact ? 'on' : 'off',
      lineNumbersMinChars: isCompact ? 3 : 5,
      glyphMargin: !isCompact,
      folding: !isCompact,
    })
  }, [monacoReady, isCompact])

  // Sync active tab content / language / readOnly into existing Monaco instance
  useEffect(() => {
    if (!monacoReady || !editorRef.current || !showTextEditor || !activeTab) return
    const ed = editorRef.current
    if (ed.getValue() !== activeTab.content) {
      suppressChangeRef.current = true
      ed.setValue(activeTab.content)
      suppressChangeRef.current = false
    }
    const model = ed.getModel()
    if (model && window.monaco) {
      window.monaco.editor.setModelLanguage(model, detectLanguage(activeTab.entry.name))
    }
    ed.updateOptions({ readOnly: isReadOnly })
  }, [
    monacoReady,
    showTextEditor,
    activeTab?.entry.path,
    activeTab?.state,
    activeTab?.fileData?.preview_mode,
    isReadOnly,
  ]) // eslint-disable-line react-hooks/exhaustive-deps

  // Sync theme
  useEffect(() => {
    if (monacoReady && window.monaco) {
      window.monaco.editor.setTheme(dark ? 'vs-dark' : 'vs')
    }
  }, [dark, monacoReady])

  if (!activeTab) return null

  const downloadURL = api.filesDownloadURL(nodeId, [activeTab.entry.path], 'raw', false)
  const inlineURL = api.filesDownloadURL(nodeId, [activeTab.entry.path], 'raw', true)

  return (
    <div className="flex-1 min-w-0 h-full flex flex-col bg-white dark:bg-zinc-950 overflow-hidden">
      {/* VS Code-style Tab Bar */}
      <div className="h-9 border-b border-zinc-200 dark:border-zinc-800 bg-zinc-100/80 dark:bg-zinc-900/90 flex items-center justify-between shrink-0">
        <div className="flex-1 min-w-0 flex items-center overflow-x-auto h-full">
          {tabs.map((tab) => {
            const isActive = tab.entry.path === activeTab.entry.path
            const isDirty = tab.content !== tab.savedContent
            return (
              <div
                key={tab.entry.path}
                onClick={() => onSelectTab(tab.entry.path)}
                title={tab.entry.path}
                className={`group h-full flex items-center gap-1.5 px-3 text-xs border-r border-zinc-200 dark:border-zinc-800 cursor-pointer shrink-0 max-w-[200px] select-none transition-colors ${
                  isActive
                    ? 'bg-white dark:bg-zinc-950 text-zinc-900 dark:text-zinc-100 font-medium border-t-2 border-t-indigo-500'
                    : 'text-zinc-500 dark:text-zinc-400 hover:bg-zinc-200/50 dark:hover:bg-zinc-800/60'
                }`}
              >
                {isImageFile(tab.entry.name) ? (
                  <FileImage className="w-3.5 h-3.5 text-emerald-500 shrink-0" />
                ) : (
                  <FileCode2 className="w-3.5 h-3.5 text-indigo-500 shrink-0" />
                )}
                <span className="truncate">{tab.entry.name}</span>
                {isDirty && (
                  <span
                    className="w-2 h-2 rounded-full bg-amber-500 shrink-0"
                    title="未保存"
                  />
                )}
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation()
                    onCloseTab(tab.entry.path)
                  }}
                  title="关闭标签页"
                  className="p-0.5 rounded hover:bg-zinc-200 dark:hover:bg-zinc-700 text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200 ml-0.5 cursor-pointer"
                >
                  <X className="w-3 h-3" />
                </button>
              </div>
            )
          })}
        </div>

        <button
          type="button"
          onClick={onShowTable}
          title="切换回目录文件列表（保留已打开标签页）"
          className="h-full px-2.5 flex items-center gap-1 text-[11px] text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100 hover:bg-zinc-200/60 dark:hover:bg-zinc-800 border-l border-zinc-200 dark:border-zinc-800 shrink-0 cursor-pointer"
        >
          <PanelLeftClose className="w-3.5 h-3.5" />
          <span className="hidden sm:inline">文件列表</span>
        </button>
      </div>

      {/* Sub-header: Active File Meta & Action Buttons */}
      <div className="px-3 py-1.5 border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50/70 dark:bg-zinc-900/40 flex flex-wrap items-center justify-between gap-2 shrink-0 text-[11px]">
        <div className="flex items-center gap-2 min-w-0 font-mono text-zinc-500 dark:text-zinc-400">
          <span className="truncate" title={activeTab.entry.path}>
            {activeTab.entry.path}
          </span>
          <span className="shrink-0">· {formatBytes(activeTab.entry.size)}</span>
          <span className="shrink-0">· {activeTab.entry.mode}</span>
          {activeTab.fileData?.preview_mode === 'head' && (
            <span className="px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-600 dark:text-amber-400 font-sans shrink-0">
              仅预览开头 256 KB（只读）
            </span>
          )}
          {activeTab.fileData?.preview_mode === 'tail' && (
            <span className="px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-600 dark:text-amber-400 font-sans shrink-0">
              仅预览末尾 256 KB（只读）
            </span>
          )}
          {fallbackTextarea && showTextEditor && (
            <span className="px-1.5 py-0.5 rounded bg-zinc-200 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-400 font-sans shrink-0">
              离线纯文本模式
            </span>
          )}
        </div>

        <div className="flex items-center gap-1.5 shrink-0">
          {saveNotice && (
            <span className="inline-flex items-center gap-1 text-emerald-600 dark:text-emerald-400">
              <Check className="w-3.5 h-3.5" />
              {saveNotice}
            </span>
          )}
          {saveError && (
            <span className="text-rose-600 dark:text-rose-400 max-w-xs truncate">{saveError}</span>
          )}
          {canSave && (
            <button
              type="button"
              onClick={handleSave}
              disabled={saving || !dirty}
              title="保存 (Ctrl/Cmd + S)"
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md text-xs font-medium bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white cursor-pointer"
            >
              {saving ? (
                <Loader2 className="w-3 h-3 animate-spin" />
              ) : (
                <Save className="w-3 h-3" />
              )}
              保存
            </button>
          )}
          <a
            href={downloadURL}
            className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-xs border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-700 dark:text-zinc-300"
            title="下载文件"
          >
            <Download className="w-3 h-3" />
            下载
          </a>
        </div>
      </div>

      {/* Main Content Area */}
      <div className="flex-1 min-h-0 relative bg-white dark:bg-[#1e1e1e]">
        {activeTab.state === 'loading' && (
          <div className="h-full flex items-center justify-center gap-2 text-xs text-zinc-500">
            <Loader2 className="w-4 h-4 animate-spin" />
            正在读取文件…
          </div>
        )}

        {activeTab.state === 'error' && (
          <div className="h-full flex flex-col items-center justify-center gap-3 p-6 text-center">
            <AlertTriangle className="w-8 h-8 text-rose-500" />
            <div className="text-sm font-medium text-rose-600 dark:text-rose-400 max-w-md">
              {activeTab.error}
            </div>
            <div className="flex flex-wrap items-center justify-center gap-2">
              <a
                href={downloadURL}
                className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white"
              >
                <Download className="w-3.5 h-3.5" />
                直接下载
              </a>
              <button
                type="button"
                onClick={() => onLoadTabContent(activeTab.entry.path, 'tail')}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
              >
                <ArrowDownToLine className="w-3.5 h-3.5" />
                仅预览末尾 256 KB
              </button>
            </div>
          </div>
        )}

        {activeTab.state === 'confirm_large' && (
          <div className="h-full flex flex-col items-center justify-center gap-3 p-6 text-center">
            <AlertTriangle className="w-9 h-9 text-amber-500" />
            <div className="text-sm font-semibold">
              文件较大（{formatBytes(activeTab.entry.size)}）
            </div>
            <p className="text-xs text-zinc-500 dark:text-zinc-400 max-w-md">
              在线完整加载超过 1 MB 的文件可能消耗较多带宽或导致编辑器短暂卡顿。请选择操作：
            </p>
            <div className="flex flex-wrap items-center justify-center gap-2 mt-1">
              <button
                type="button"
                onClick={() => onLoadTabContent(activeTab.entry.path, 'full')}
                className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white cursor-pointer"
              >
                继续完整加载并编辑
              </button>
              <button
                type="button"
                onClick={() => onLoadTabContent(activeTab.entry.path, 'tail')}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
              >
                <ArrowDownToLine className="w-3.5 h-3.5" />
                仅预览末尾 256 KB
              </button>
              <a
                href={downloadURL}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800"
              >
                <Download className="w-3.5 h-3.5" />
                直接下载
              </a>
            </div>
          </div>
        )}

        {activeTab.state === 'too_large' && (
          <div className="h-full flex flex-col items-center justify-center gap-3 p-6 text-center">
            <ShieldAlert className="w-9 h-9 text-rose-500" />
            <div className="text-sm font-semibold">
              超大文件（{formatBytes(activeTab.entry.size)}），已拒绝完整读取
            </div>
            <p className="text-xs text-zinc-500 dark:text-zinc-400 max-w-md">
              为避免浏览器内存溢出与节点带宽拥堵，超过 10 MB 的文件不支持在线完整加载。你可以直接下载到本地，或只读预览开头 / 末尾 256 KB（适合排查超大日志）。
            </p>
            <div className="flex flex-wrap items-center justify-center gap-2 mt-1">
              <a
                href={downloadURL}
                className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white"
              >
                <Download className="w-3.5 h-3.5" />
                直接下载到本地
              </a>
              <button
                type="button"
                onClick={() => onLoadTabContent(activeTab.entry.path, 'head')}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
              >
                <ArrowUpToLine className="w-3.5 h-3.5" />
                预览开头 256 KB（只读）
              </button>
              <button
                type="button"
                onClick={() => onLoadTabContent(activeTab.entry.path, 'tail')}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
              >
                <ArrowDownToLine className="w-3.5 h-3.5" />
                预览末尾 256 KB（只读）
              </button>
            </div>
          </div>
        )}

        {activeTab.state === 'confirm_media' && (
          <div className="h-full flex flex-col items-center justify-center gap-3 p-6 text-center">
            <AlertTriangle className="w-9 h-9 text-amber-500" />
            <div className="text-sm font-semibold">
              媒体文件较大（{formatBytes(activeTab.entry.size)}）
            </div>
            <p className="text-xs text-zinc-500 dark:text-zinc-400 max-w-md">
              在线预览超过 20 MB 的图片或 PDF 可能耗时较长。确认继续在线预览还是直接下载？
            </p>
            <div className="flex flex-wrap items-center justify-center gap-2 mt-1">
              <button
                type="button"
                onClick={() => onAllowMedia(activeTab.entry.path)}
                className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white cursor-pointer"
              >
                继续在线预览
              </button>
              <a
                href={downloadURL}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs border border-zinc-200 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800"
              >
                <Download className="w-3.5 h-3.5" />
                直接下载
              </a>
            </div>
          </div>
        )}

        {activeTab.state === 'ready' && isImg && (
          <div className="h-full overflow-auto flex items-center justify-center p-6 bg-zinc-100 dark:bg-zinc-900">
            <img
              src={inlineURL}
              alt={activeTab.entry.name}
              className="max-w-full max-h-full object-contain rounded shadow"
            />
          </div>
        )}

        {activeTab.state === 'ready' && isPdf && (
          <iframe src={inlineURL} title={activeTab.entry.name} className="w-full h-full border-0" />
        )}

        {activeTab.state === 'ready' && !isImg && !isPdf && activeTab.fileData?.is_binary && (
          <div className="h-full flex flex-col items-center justify-center gap-3 p-6 text-center">
            <div className="text-sm text-zinc-600 dark:text-zinc-300">
              该文件为二进制文件（{activeTab.fileData.mime_type}，
              {formatBytes(activeTab.fileData.size)}），不支持在线文本编辑。
            </div>
            <a
              href={downloadURL}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white"
            >
              <Download className="w-3.5 h-3.5" />
              直接下载到本地
            </a>
          </div>
        )}

        {showTextEditor && fallbackTextarea && (
          <textarea
            value={activeTab.content}
            readOnly={isReadOnly}
            onChange={(e) => onChangeContent(activeTab.entry.path, e.target.value)}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
                e.preventDefault()
                handleSave()
              }
            }}
            spellCheck={false}
            className="w-full h-full p-4 font-mono text-xs leading-5 bg-white dark:bg-zinc-950 text-zinc-900 dark:text-zinc-100 resize-none focus:outline-none"
          />
        )}

        {showTextEditor && !fallbackTextarea && (
          <>
            {!monacoReady && (
              <div className="absolute inset-0 z-10 flex items-center justify-center gap-2 text-xs text-zinc-500 bg-white/90 dark:bg-zinc-950/90">
                <Loader2 className="w-4 h-4 animate-spin" />
                正在加载 Monaco 编辑器…
              </div>
            )}
            <div ref={containerRef} className="w-full h-full" />
          </>
        )}
      </div>
    </div>
  )
}
