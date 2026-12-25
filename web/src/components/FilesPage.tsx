import { Dialog } from './Dialog'
import { useDraft, type DraftRef } from './DraftGuard'
import { actionUnavailable } from '../nodeActions'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  AlertTriangle,
  Archive,
  ArrowUp,
  Check,
  ChevronRight,
  Copy,
  Download,
  Eye,
  EyeOff,
  File,
  FileArchive,
  FileCode2,
  FileImage,
  FilePlus2,
  FileText,
  Folder,
  FolderInput,
  FolderPlus,
  FolderTree,
  FolderUp,
  HardDrive,
  Link2,
  Loader2,
  MoreVertical,
  Pencil,
  RefreshCw,
  Shield,
  Terminal,
  Trash2,
  Upload,
  X,
} from 'lucide-react'
import { api, formatBytes } from '../api'
import type { FileEntry, FileListResult, NodeView } from '../types'
import {
  FileEditorPane,
  isImageFile,
  isPdfFile,
  MEDIA_CONFIRM_BYTES,
  TEXT_CONFIRM_BYTES,
  TEXT_HARD_LIMIT_BYTES,
  type EditorTab,
} from './FileEditorPane'
import { FileTreeSidebar } from './FileTreeSidebar'

interface FilesPageProps {
  nodeId: string
  nodes: NodeView[]
  initialPath?: string
  onConsumedInitialPath?: () => void
  draft: DraftRef
  onJumpToNodes: () => void
  onOpenTerminal?: (nodeId: string, nodeName: string, cwd: string) => void
  search: string
  refreshTick: number
  dark: boolean
}

interface UploadTask {
  id: string
  relPath: string
  size: number
  loaded: number
  status: 'queued' | 'uploading' | 'done' | 'error' | 'aborted'
  error?: string
  abort?: () => void
}

type SortField = 'name' | 'size' | 'mod_time'

type ActionModal =
  | null
  | { kind: 'mkdir'; name: string }
  | { kind: 'touch'; name: string }
  | { kind: 'rename'; entry: FileEntry; newName: string }
  | { kind: 'move' | 'copy'; entries: FileEntry[]; destDir: string }
  | { kind: 'chmod'; entries: FileEntry[]; mode: string; recursive: boolean }
  | { kind: 'extract'; entry: FileEntry; destDir: string }
  | { kind: 'delete'; entries: FileEntry[] }

function isExtractable(name: string): boolean {
  const lower = name.toLowerCase()
  return (
    lower.endsWith('.zip') ||
    lower.endsWith('.tar.gz') ||
    lower.endsWith('.tgz') ||
    lower.endsWith('.tar')
  )
}

function joinPath(dir: string, name: string): string {
  const cleanName = name.replace(/^\/+/, '')
  if (!dir || dir === '/') return '/' + cleanName
  return dir.replace(/\/+$/, '') + '/' + cleanName
}

function formatModTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function fileIcon(entry: FileEntry) {
  if (entry.is_dir) {
    return <Folder className="w-4 h-4 text-amber-500 shrink-0" />
  }
  const ext = (entry.ext || '').toLowerCase()
  if (['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'ico', 'bmp'].includes(ext)) {
    return <FileImage className="w-4 h-4 text-emerald-500 shrink-0" />
  }
  if (['zip', 'gz', 'tgz', 'tar', 'bz2', 'xz', '7z', 'rar'].includes(ext)) {
    return <FileArchive className="w-4 h-4 text-purple-500 shrink-0" />
  }
  if (
    [
      'ts', 'tsx', 'js', 'jsx', 'go', 'py', 'rs', 'sh', 'bash', 'yml', 'yaml', 'json',
      'toml', 'ini', 'conf', 'service', 'sql', 'html', 'css', 'xml', 'c', 'cpp', 'h',
      'java', 'php', 'rb', 'env',
    ].includes(ext) ||
    ['dockerfile', 'makefile', 'caddyfile'].includes(entry.name.toLowerCase())
  ) {
    return <FileCode2 className="w-4 h-4 text-indigo-500 shrink-0" />
  }
  if (['txt', 'md', 'log', 'csv'].includes(ext)) {
    return <FileText className="w-4 h-4 text-sky-500 shrink-0" />
  }
  return <File className="w-4 h-4 text-zinc-400 shrink-0" />
}

// Recursively collect dropped files/folders preserving relative paths
async function collectDroppedFiles(
  dataTransfer: DataTransfer
): Promise<{ file: File; relPath: string }[]> {
  const items = Array.from(dataTransfer.items || [])
  const out: { file: File; relPath: string }[] = []

  type FSEntry = {
    isFile: boolean
    isDirectory: boolean
    name: string
    file?: (cb: (f: File) => void, err?: (e: unknown) => void) => void
    createReader?: () => { readEntries: (cb: (entries: FSEntry[]) => void, err?: (e: unknown) => void) => void }
  }

  const walk = async (entry: FSEntry, prefix: string): Promise<void> => {
    if (entry.isFile && entry.file) {
      await new Promise<void>((resolve) => {
        entry.file!(
          (f) => {
            out.push({ file: f, relPath: prefix ? `${prefix}/${f.name}` : f.name })
            resolve()
          },
          () => resolve()
        )
      })
      return
    }
    if (entry.isDirectory && entry.createReader) {
      const reader = entry.createReader()
      const nextPrefix = prefix ? `${prefix}/${entry.name}` : entry.name
      while (true) {
        const batch = await new Promise<FSEntry[]>((resolve) => {
          reader.readEntries(
            (entries) => resolve(entries),
            () => resolve([])
          )
        })
        if (batch.length === 0) break
        for (const child of batch) {
          await walk(child, nextPrefix)
        }
      }
    }
  }

  let usedEntries = false
  for (const item of items) {
    const webkitGet = (item as DataTransferItem & { webkitGetAsEntry?: () => FSEntry | null })
      .webkitGetAsEntry
    if (typeof webkitGet === 'function') {
      const entry = webkitGet.call(item)
      if (entry) {
        usedEntries = true
        await walk(entry, '')
      }
    }
  }
  if (!usedEntries) {
    for (const f of Array.from(dataTransfer.files || [])) {
      out.push({ file: f, relPath: f.name })
    }
  }
  return out
}

export function FilesPage({
  nodeId,
  nodes,
  initialPath,
  onConsumedInitialPath,
  draft,
  onJumpToNodes,
  onOpenTerminal,
  search,
  refreshTick,
  dark,
}: FilesPageProps) {
  const effectiveNode = nodes.find(n => n.id === nodeId)
  const terminalReason = actionUnavailable(effectiveNode, 'host')
  const activeNodeId = effectiveNode?.id || ''
  const readOnly = !effectiveNode?.is_local && !!effectiveNode?.capabilities?.includes('verified_tls_v1') && !effectiveNode.capabilities.includes('file_write')

  const [currentPath, setCurrentPath] = useState(initialPath || '')
  const [savingFile, setSavingFile] = useState(false)
  const [treeVisible, setTreeVisible] = useState(true)
  const directoryRequest = useRef(0)
  const pathRef = useRef(currentPath)
  pathRef.current = currentPath
  const [editingPath, setEditingPath] = useState(false)
  const [pathInput, setPathInput] = useState('')
  const [listing, setListRes] = useState<FileListResult | null>(null)
  const listRes = listing?.path === currentPath ? listing : null
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [toast, setToast] = useState<{ type: 'ok' | 'err'; text: string } | null>(null)

  const [showHidden, setShowHidden] = useState(true)
  const [sortField, setSortField] = useState<SortField>('name')
  const [sortAsc, setSortAsc] = useState(true)
  const [selectedPaths, setSelectedPaths] = useState<Set<string>>(new Set())

  const [treeRoot, setTreeRoot] = useState<string>('')
  const [treeCache, setTreeCache] = useState<Record<string, FileEntry[]>>({})
  const [expandedDirs, setExpandedDirs] = useState<Set<string>>(new Set())
  const [loadingDirs, setLoadingDirs] = useState<Set<string>>(new Set())
  const [rightMode, setRightMode] = useState<'table' | 'editor'>('table')
  const [openTabs, setOpenTabs] = useState<EditorTab[]>([])
  const [activeTabPath, setActiveTabPath] = useState<string>('')
  const [sidebarWidth, setSidebarWidth] = useState<number>(272)
  const resizingRef = useRef<{ startX: number; startW: number } | null>(null)
  const [modal, setModal] = useState<ActionModal>(null)
  const [modalBusy, setModalBusy] = useState(false)
  const [modalError, setModalError] = useState('')
  const [mobileTreeOpen, setMobileTreeOpen] = useState(false)
  const [mobileActionEntry, setMobileActionEntry] = useState<FileEntry | null>(null)

  useEffect(() => {
    if (!mobileTreeOpen && !mobileActionEntry) return
    // A hidden modal still makes the rest of the page inert.
    const closeHiddenDialogs = () => {
      if (window.matchMedia('(min-width: 80rem)').matches) setMobileTreeOpen(false)
      if (window.matchMedia('(min-width: 48rem)').matches) setMobileActionEntry(null)
    }
    window.addEventListener('resize', closeHiddenDialogs)
    return () => window.removeEventListener('resize', closeHiddenDialogs)
  }, [mobileTreeOpen, mobileActionEntry])


  const [dragOver, setDragOver] = useState(false)
  const [uploads, setUploads] = useState<UploadTask[]>([])
  const fileInputRef = useRef<HTMLInputElement | null>(null)
  const folderInputRef = useRef<HTMLInputElement | null>(null)

  const showToast = useCallback((type: 'ok' | 'err', text: string) => {
    setToast({ type, text })
    window.setTimeout(() => {
      setToast((cur) => (cur?.text === text ? null : cur))
    }, 3500)
  }, [])

  // Handle initialPath jump (from NodesPage or ServiceDrawer)
  useEffect(() => {
    if (initialPath) {
      setTreeRoot(initialPath)
      setCurrentPath(initialPath)
      setExpandedDirs(new Set())
      setRightMode('table')
      onConsumedInitialPath?.()
    }
  }, [initialPath, onConsumedInitialPath])

  // Resizable split sidebar drag handling
  useEffect(() => {
    const onMove = (e: MouseEvent) => {
      if (!resizingRef.current) return
      const delta = e.clientX - resizingRef.current.startX
      const next = Math.max(200, Math.min(520, resizingRef.current.startW + delta))
      setSidebarWidth(next)
    }
    const onUp = () => {
      resizingRef.current = null
      document.body.style.cursor = ''
      document.body.style.userSelect = ''
    }
    window.addEventListener('mousemove', onMove)
    window.addEventListener('mouseup', onUp)
    return () => {
      window.removeEventListener('mousemove', onMove)
      window.removeEventListener('mouseup', onUp)
    }
  }, [])

  const loadTabContent = useCallback(
    async (path: string, mode: 'full' | 'head' | 'tail') => {
      if (!activeNodeId) return
      setOpenTabs((prev) =>
        prev.map((t) =>
          t.entry.path === path ? { ...t, state: 'loading', error: undefined } : t
        )
      )
      try {
        const res = await api.filesRead(activeNodeId, path, mode)
        setOpenTabs((prev) =>
          prev.map((t) =>
            t.entry.path === path
              ? {
                  ...t,
                  state: 'ready',
                  fileData: res,
                  content: res.content,
                  savedContent: res.content,
                  error: undefined,
                }
              : t
          )
        )
      } catch (e: unknown) {
        const msg = e instanceof Error ? e.message : String(e)
        setOpenTabs((prev) =>
          prev.map((t) =>
            t.entry.path === path ? { ...t, state: 'error', error: msg } : t
          )
        )
      }
    },
    [activeNodeId]
  )

  const fetchTreeDir = useCallback(
    async (dirPath: string) => {
      if (!activeNodeId || !effectiveNode?.online || !effectiveNode?.supports_file_manager) return
      setLoadingDirs((prev) => {
        const next = new Set(prev)
        next.add(dirPath)
        return next
      })
      try {
        const res = await api.filesList(activeNodeId, dirPath)
        setTreeCache((prev) => ({ ...prev, [res.path]: res.entries }))
        return res
      } catch {
        return null
      } finally {
        setLoadingDirs((prev) => {
          const next = new Set(prev)
          next.delete(dirPath)
          return next
        })
      }
    },
    [activeNodeId, effectiveNode]
  )

  const handleChangeTreeRoot = useCallback(
    (newRoot: string) => {
      setTreeRoot(newRoot)
      setCurrentPath(newRoot)
      setExpandedDirs(new Set())
      setRightMode('table')
      void fetchTreeDir(newRoot)
    },
    [fetchTreeDir]
  )

  const handleToggleExpand = useCallback(
    (dirPath: string) => {
      setExpandedDirs((prev) => {
        const next = new Set(prev)
        if (next.has(dirPath)) {
          next.delete(dirPath)
        } else {
          next.add(dirPath)
          if (!treeCache[dirPath]) {
            void fetchTreeDir(dirPath)
          }
        }
        return next
      })
    },
    [fetchTreeDir, treeCache]
  )

  const handleRefreshTree = useCallback(() => {
    if (!treeRoot) return
    void fetchTreeDir(treeRoot)
    for (const dir of expandedDirs) {
      void fetchTreeDir(dir)
    }
  }, [expandedDirs, fetchTreeDir, treeRoot])

  const openFileEntry = useCallback(
    (entry: FileEntry) => {
      setRightMode('editor')
      const existing = openTabs.find((t) => t.entry.path === entry.path)
      if (existing) {
        setActiveTabPath(entry.path)
        return
      }

      const isMedia = isImageFile(entry.name) || isPdfFile(entry.name)
      let initialState: EditorTab['state'] = 'loading'
      let shouldFetch = false

      if (isMedia) {
        initialState = entry.size > MEDIA_CONFIRM_BYTES ? 'confirm_media' : 'ready'
      } else if (entry.size > TEXT_HARD_LIMIT_BYTES) {
        initialState = 'too_large'
      } else if (entry.size > TEXT_CONFIRM_BYTES) {
        initialState = 'confirm_large'
      } else {
        initialState = 'loading'
        shouldFetch = true
      }

      const newTab: EditorTab = {
        entry,
        state: initialState,
        content: '',
        savedContent: '',
        mediaAllowed: isMedia && initialState === 'ready',
      }
      setOpenTabs((prev) => [...prev, newTab])
      setActiveTabPath(entry.path)

      if (shouldFetch) {
        void loadTabContent(entry.path, 'full')
      }
    },
    [loadTabContent, openTabs]
  )

  const handleCloseTab = useCallback(
    (path: string) => {
      const target = openTabs.find((t) => t.entry.path === path)
      if (target && target.content !== target.savedContent) {
        if (!window.confirm(`文件「${target.entry.name}」有未保存的修改，确定关闭吗？`)) {
          return
        }
      }
      setOpenTabs((prev) => {
        const idx = prev.findIndex((t) => t.entry.path === path)
        const next = prev.filter((t) => t.entry.path !== path)
        if (activeTabPath === path) {
          const fallback = next[Math.min(idx, next.length - 1)]
          setActiveTabPath(fallback ? fallback.entry.path : '')
        }
        if (next.length === 0) {
          setRightMode('table')
        }
        return next
      })
    },
    [activeTabPath, openTabs]
  )

  const loadDirectory = useCallback(
    async (targetPath?: string) => {
      if (!activeNodeId || !effectiveNode || currentPath !== pathRef.current) return
      const request = ++directoryRequest.current
      if (!effectiveNode.online || !effectiveNode.supports_file_manager) {
        setListRes(null)
        return
      }
      const p = targetPath !== undefined ? targetPath : currentPath
      setLoading(true)
      setError('')
      try {
        const res = await api.filesList(activeNodeId, p)
        if (request !== directoryRequest.current || pathRef.current !== p) return
        setListRes(res)
        setCurrentPath(res.path)
        setPathInput(res.path)
        setTreeCache((prev) => ({ ...prev, [res.path]: res.entries }))
        setTreeRoot((prev) => (prev ? prev : res.path))
        setSelectedPaths(new Set())
      } catch (e: unknown) {
        if (request !== directoryRequest.current) return
        setListRes(null)
        setError(e instanceof Error ? e.message : String(e))
      } finally {
        if (request === directoryRequest.current) setLoading(false)
      }
    },
    [activeNodeId, currentPath, effectiveNode]
  )

  useEffect(() => {
    setSelectedPaths(new Set())
    loadDirectory(currentPath)
    return () => { directoryRequest.current++ }
  }, [activeNodeId, currentPath, refreshTick, effectiveNode?.online, effectiveNode?.supports_file_manager]) // eslint-disable-line react-hooks/exhaustive-deps

  const emptyLabel = error ? '目录加载失败' : search.trim() ? '没有匹配的文件或文件夹'
    : listRes?.entries.length ? '文件已被隐藏' : '当前目录为空'
  const visibleEntries = useMemo(() => {
    const raw = listRes?.entries || []
    const q = search.trim().toLowerCase()
    const filtered = raw.filter((e) => {
      if (!showHidden && e.name.startsWith('.')) return false
      if (q && !e.name.toLowerCase().includes(q)) return false
      return true
    })
    const sorted = [...filtered].sort((a, b) => {
      if (a.is_dir !== b.is_dir) return a.is_dir ? -1 : 1
      let cmp = 0
      if (sortField === 'name') {
        cmp = a.name.toLowerCase().localeCompare(b.name.toLowerCase())
      } else if (sortField === 'size') {
        cmp = a.size - b.size
      } else {
        cmp = a.mod_time.localeCompare(b.mod_time)
      }
      return sortAsc ? cmp : -cmp
    })
    return sorted
  }, [listRes, search, showHidden, sortField, sortAsc])

  const selectedEntries = useMemo(
    () => visibleEntries.filter((e) => selectedPaths.has(e.path)),
    [visibleEntries, selectedPaths]
  )

  const dirtyPaths = useMemo(
    () => new Set(openTabs.filter((t) => t.content !== t.savedContent).map((t) => t.entry.path)),
    [openTabs]
  )

  useDraft(draft, dirtyPaths.size || savingFile ? {
    busy: savingFile,
    label: `「${effectiveNode?.name}」有 ${dirtyPaths.size} 个文件尚未保存`,
    save: async () => {
      if (readOnly || !effectiveNode?.online) throw new Error('节点离线或没有写入权限，无法保存')
      for (const tab of openTabs) {
        if (!dirtyPaths.has(tab.entry.path)) continue
        await api.filesWrite(activeNodeId, tab.entry.path, tab.content)
        setOpenTabs(prev => prev.map(t => t.entry.path === tab.entry.path ? { ...t, savedContent: tab.content } : t))
      }
    },
  } : null)

  const allSelected =
    visibleEntries.length > 0 && visibleEntries.every((e) => selectedPaths.has(e.path))

  const toggleSelectAll = () => {
    if (allSelected) {
      setSelectedPaths(new Set())
    } else {
      setSelectedPaths(new Set(visibleEntries.map((e) => e.path)))
    }
  }

  const toggleSelect = (p: string) => {
    setSelectedPaths((prev) => {
      const next = new Set(prev)
      if (next.has(p)) next.delete(p)
      else next.add(p)
      return next
    })
  }

  const toggleSort = (field: SortField) => {
    if (sortField === field) {
      setSortAsc((a) => !a)
    } else {
      setSortField(field)
      setSortAsc(field === 'name')
    }
  }

  // Breadcrumb segments
  const breadcrumbs = useMemo(() => {
    const p = listRes?.path || currentPath || '/'
    if (p === '/') return [{ label: '/', path: '/' }]
    const parts = p.split('/').filter(Boolean)
    const items = [{ label: '/', path: '/' }]
    let acc = ''
    for (const part of parts) {
      acc += '/' + part
      items.push({ label: part, path: acc })
    }
    return items
  }, [listRes?.path, currentPath])

  // Upload runner (uploads sequentially with 2 concurrent workers for stability)
  const startUploads = useCallback(
    async (items: { file: File; relPath: string }[]) => {
      if (readOnly || loading || error || !listRes || !activeNodeId || !currentPath || items.length === 0) return
      const newTasks: UploadTask[] = items.map((it, idx) => ({
        id: `${Date.now()}-${idx}-${Math.random().toString(36).slice(2, 7)}`,
        relPath: it.relPath,
        size: it.file.size,
        loaded: 0,
        status: 'queued',
      }))
      setUploads((prev) => [...newTasks, ...prev])

      let anySucceeded = false
      let cursor = 0
      const runWorker = async () => {
        while (cursor < items.length) {
          const i = cursor++
          const item = items[i]
          const task = newTasks[i]
          const req = api.filesUpload(activeNodeId, currentPath, item.relPath, item.file, (loaded) => {
            setUploads((prev) =>
              prev.map((t) => (t.id === task.id ? { ...t, loaded, status: 'uploading' } : t))
            )
          })
          setUploads((prev) =>
            prev.map((t) =>
              t.id === task.id ? { ...t, status: 'uploading', abort: req.abort } : t
            )
          )
          try {
            await req.promise
            anySucceeded = true
            setUploads((prev) =>
              prev.map((t) =>
                t.id === task.id
                  ? { ...t, loaded: t.size, status: 'done', abort: undefined }
                  : t
              )
            )
          } catch (e: unknown) {
            const msg = e instanceof Error ? e.message : String(e)
            const aborted = msg.includes('取消')
            setUploads((prev) =>
              prev.map((t) =>
                t.id === task.id
                  ? { ...t, status: aborted ? 'aborted' : 'error', error: msg, abort: undefined }
                  : t
              )
            )
          }
        }
      }

      const workers = Array.from({ length: Math.min(2, items.length) }, () => runWorker())
      await Promise.all(workers)
      if (anySucceeded) {
        loadDirectory(currentPath)
      }
    },
    [activeNodeId, currentPath, loadDirectory, readOnly, listRes, loading, error]
  )

  const handleFileInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(e.target.files || [])
    e.target.value = ''
    if (files.length === 0) return
    const items = files.map((f) => ({
      file: f,
      relPath: (f as File & { webkitRelativePath?: string }).webkitRelativePath || f.name,
    }))
    startUploads(items)
  }

  const handleDrop = async (e: React.DragEvent) => {
    e.preventDefault()
    setDragOver(false)
    if (!effectiveNode?.online || !effectiveNode?.supports_file_manager) return
    const items = await collectDroppedFiles(e.dataTransfer)
    if (items.length > 0) {
      startUploads(items)
    }
  }

  const triggerDownload = (paths: string[], format?: 'raw' | 'zip' | 'tar.gz') => {
    if (!activeNodeId || paths.length === 0) return
    const url = api.filesDownloadURL(activeNodeId, paths, format, false)
    const a = document.createElement('a')
    a.href = url
    a.style.display = 'none'
    document.body.appendChild(a)
    a.click()
    a.remove()
  }

  const handleModalSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!modal || !activeNodeId || modalBusy) return
    setModalBusy(true)
    setModalError('')
    try {
      if (modal.kind === 'mkdir') {
        const name = modal.name.trim()
        if (!name) throw new Error('请输入文件夹名称')
        await api.filesMkdir(activeNodeId, joinPath(currentPath, name))
        showToast('ok', `已创建文件夹 ${name}`)
      } else if (modal.kind === 'touch') {
        const name = modal.name.trim()
        if (!name) throw new Error('请输入文件名称')
        await api.filesTouch(activeNodeId, joinPath(currentPath, name))
        showToast('ok', `已创建文件 ${name}`)
      } else if (modal.kind === 'rename') {
        const newName = modal.newName.trim()
        if (!newName || newName.includes('/')) throw new Error('请输入有效的新名称（不能包含 /）')
        const parentDir = modal.entry.path.slice(0, modal.entry.path.lastIndexOf('/')) || '/'
        await api.filesRename(activeNodeId, modal.entry.path, joinPath(parentDir, newName))
        showToast('ok', `已重命名为 ${newName}`)
      } else if (modal.kind === 'move') {
        const dst = modal.destDir.trim()
        if (!dst) throw new Error('请输入目标目录')
        await api.filesMove(
          activeNodeId,
          modal.entries.map((x) => x.path),
          dst
        )
        showToast('ok', `已移动 ${modal.entries.length} 项到 ${dst}`)
      } else if (modal.kind === 'copy') {
        const dst = modal.destDir.trim()
        if (!dst) throw new Error('请输入目标目录')
        await api.filesCopy(
          activeNodeId,
          modal.entries.map((x) => x.path),
          dst
        )
        showToast('ok', `已复制 ${modal.entries.length} 项到 ${dst}`)
      } else if (modal.kind === 'chmod') {
        const mode = modal.mode.trim()
        if (!/^[0-7]{3,4}$/.test(mode)) throw new Error('请输入 3~4 位八进制权限，如 0644 或 755')
        await api.filesChmod(
          activeNodeId,
          modal.entries.map((x) => x.path),
          mode,
          modal.recursive
        )
        showToast('ok', `已更新 ${modal.entries.length} 项权限为 ${mode}`)
      } else if (modal.kind === 'extract') {
        const res = await api.filesExtract(activeNodeId, modal.entry.path, modal.destDir.trim())
        showToast('ok', `解压完成：${res.files_count} 个文件，${res.dirs_count} 个目录`)
      } else if (modal.kind === 'delete') {
        await api.filesDelete(
          activeNodeId,
          modal.entries.map((x) => x.path)
        )
        showToast('ok', `已删除 ${modal.entries.length} 项`)
      }
      setModal(null)
      await loadDirectory(currentPath)
    } catch (err: unknown) {
      setModalError(err instanceof Error ? err.message : String(err))
    } finally {
      setModalBusy(false)
    }
  }

  return (
    <div
      className="space-y-4 relative"
      onDragOver={(e) => {
        e.preventDefault()
        if (!dragOver) setDragOver(true)
      }}
      onDragLeave={(e) => {
        if (e.currentTarget.contains(e.relatedTarget as Node)) return
        setDragOver(false)
      }}
      onDrop={handleDrop}
    >
      {/* Drag Overlay */}
      {dragOver && (
        <div className="fixed inset-0 z-40 bg-indigo-600/15 backdrop-blur-[1px] border-2 border-dashed border-indigo-500 flex items-center justify-center pointer-events-none">
          <div className="bg-white dark:bg-zinc-900 border border-indigo-400 rounded-2xl px-8 py-6 shadow-2xl text-center">
            <FolderUp className="w-10 h-10 text-indigo-500 mx-auto mb-2" />
            <div className="text-base font-semibold">松开即可上传到当前目录</div>
            <div className="text-xs text-zinc-500 font-mono mt-1">{currentPath || '/'}</div>
          </div>
        </div>
      )}

      {/* Hidden file/folder inputs */}
      <input
        ref={fileInputRef}
        type="file"
        multiple
        className="hidden"
        onChange={handleFileInputChange}
      />
      <input
        ref={folderInputRef}
        type="file"
        multiple
        webkitdirectory=""
        className="hidden"
        onChange={handleFileInputChange}
      />

      {/* Header + Node Selector */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-semibold tracking-tight">文件管理</h1>
          <p className="text-xs text-zinc-500 dark:text-zinc-400">
            跨节点浏览文件系统、Monaco 在线编辑、拖拽上传文件/文件夹与流式打包下载
          </p>
        </div>

        <div className="flex items-center gap-2">
          {toast && (
            <span
              className={`inline-flex items-center gap-1.5 text-xs px-2.5 py-1.5 rounded-lg border ${
                toast.type === 'ok'
                  ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-600 dark:text-emerald-400'
                  : 'bg-rose-500/10 border-rose-500/30 text-rose-600 dark:text-rose-400'
              }`}
            >
              {toast.type === 'ok' ? (
                <Check className="w-3.5 h-3.5" />
              ) : (
                <AlertTriangle className="w-3.5 h-3.5" />
              )}
              {toast.text}
            </span>
          )}

          <div className="flex items-center gap-1.5 bg-white dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800 rounded-lg px-2.5 py-1.5">
            <HardDrive className="w-3.5 h-3.5 text-zinc-400" />
            <span className="text-xs font-medium">{effectiveNode?.name}</span>
          </div>
        </div>
      </div>

      {/* Offline / Legacy Agent Guards */}
      {!effectiveNode ? (
        <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 p-10 text-center text-sm text-zinc-500">
          暂无可用服务器节点
        </div>
      ) : !effectiveNode.online ? (
        <div className="rounded-xl border border-amber-500/30 bg-amber-500/5 p-8 text-center space-y-2">
          <AlertTriangle className="w-8 h-8 text-amber-500 mx-auto" />
          <div className="text-sm font-medium">节点「{effectiveNode.name}」当前离线</div>
          <div className="text-xs text-zinc-500">请等待节点重新上线，或在「节点资源」中切换至其他在线节点。</div>
        </div>
      ) : !effectiveNode.supports_file_manager ? (
        <div className="rounded-xl border border-indigo-500/30 bg-indigo-500/5 p-8 text-center space-y-3">
          <AlertTriangle className="w-8 h-8 text-indigo-500 mx-auto" />
          <div className="text-sm font-medium">
            节点「{effectiveNode.name}」当前 Agent 版本 (v{effectiveNode.agent_version || '未知'}) 暂不支持文件管理
          </div>
          <div className="text-xs text-zinc-500">
            请在节点本地策略中授权文件读取和业务目录，并确认 Agent 已完成迁移。
          </div>
          <button
            onClick={onJumpToNodes}
            className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white cursor-pointer"
          >
            查看节点
          </button>
        </div>
      ) : (
        <>
          {readOnly && <p className="text-xs text-amber-600">此节点的文件策略仅允许读取和下载。</p>}
          {/* Path Bar + Bookmarks + Action Toolbar */}
          <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/60 p-3 space-y-2.5">
            {/* Row 1: Tree Toggle (mobile) + Up + Breadcrumb / Editable Path + Refresh */}
            <div className="flex items-center gap-1.5 sm:gap-2">
              <button className="hidden xl:block rounded-lg border border-zinc-200 p-1.5 dark:border-zinc-800"
                onClick={() => setTreeVisible(v => !v)} aria-expanded={treeVisible}
                title={treeVisible ? '收起目录树' : '展开目录树'}>
                <FolderTree className="size-4" />
              </button>
              <button
                type="button"
                onClick={() => setMobileTreeOpen(true)}
                className="xl:hidden p-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer shrink-0"
                title="打开目录树"
                aria-label="打开目录树"
              >
                <FolderTree className="w-4 h-4" />
              </button>
              <button
                onClick={() => {
                  if (listRes?.parent) {
                    setCurrentPath(listRes.parent)
                    setRightMode('table')
                  }
                }}
                disabled={!listRes?.parent || loading}
                className="p-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 disabled:opacity-40 cursor-pointer"
                title="返回上级目录"
              >
                <ArrowUp className="w-4 h-4" />
              </button>

              {editingPath ? (
                <form
                  className="flex-1 flex items-center gap-1.5"
                  onSubmit={(e) => {
                    e.preventDefault()
                    setEditingPath(false)
                    const next = pathInput.trim() || '/'
                    setRightMode('table')
                    if (next === currentPath) {
                      loadDirectory(next)
                    } else {
                      setCurrentPath(next)
                    }
                  }}
                >
                  <input
                    autoFocus
                    value={pathInput}
                    onChange={(e) => setPathInput(e.target.value)}
                    onBlur={() => setEditingPath(false)}
                    className="flex-1 rounded-lg border border-indigo-500 bg-zinc-50 dark:bg-zinc-950 px-2.5 py-1 font-mono text-xs focus:outline-none"
                    placeholder="/path/to/dir"
                  />
                </form>
              ) : (
                <div
                  onClick={() => {
                    setPathInput(listRes?.path || currentPath || '/')
                    setEditingPath(true)
                  }}
                  title="点击直接输入路径跳转"
                  className="flex-1 min-w-0 flex items-center gap-0.5 overflow-x-auto rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950 px-2.5 py-1 text-xs font-mono cursor-text"
                >
                  {breadcrumbs.map((b, idx) => (
                    <span key={b.path} className="inline-flex items-center shrink-0">
                      {idx > 0 && <ChevronRight className="w-3.5 h-3.5 text-zinc-400 mx-0.5" />}
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation()
                          setCurrentPath(b.path)
                          setRightMode('table')
                        }}
                        className={`px-1 py-0.5 rounded hover:bg-zinc-200/80 dark:hover:bg-zinc-800 cursor-pointer ${
                          idx === breadcrumbs.length - 1
                            ? 'font-semibold text-zinc-900 dark:text-zinc-100'
                            : 'text-zinc-500 dark:text-zinc-400'
                        }`}
                      >
                        {b.label}
                      </button>
                    </span>
                  ))}
                </div>
              )}

              <button
                onClick={() => loadDirectory(currentPath)}
                disabled={loading}
                className="p-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                title="刷新当前目录"
              >
                <RefreshCw className={`w-4 h-4 ${loading ? 'animate-spin' : ''}`} />
              </button>
            </div>

            {/* Row 2: Bookmarks + Primary Actions */}
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5">
                {(listRes?.bookmarks || []).map((bm) => (
                  <button
                    key={bm.path}
                    onClick={() => handleChangeTreeRoot(bm.path)}
                    className={`px-2 py-0.5 rounded-md text-[11px] font-mono border transition-colors cursor-pointer ${
                      listRes?.path === bm.path
                        ? 'bg-indigo-600 text-white border-indigo-600'
                        : 'border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950 text-zinc-600 dark:text-zinc-400 hover:border-indigo-400'
                    }`}
                  >
                    {bm.label}
                  </button>
                ))}
                {listRes?.allowed_roots && listRes.allowed_roots.length > 0 && (
                  <span className="text-[11px] text-amber-600 dark:text-amber-400 ml-1">
                    受限根目录模式
                  </span>
                )}
              </div>

              <div className="flex flex-wrap items-center gap-1.5">
                {openTabs.length > 0 && rightMode === 'table' && (
                  <button
                    onClick={() => setRightMode('editor')}
                    className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs font-medium bg-indigo-500/15 text-indigo-700 dark:text-indigo-300 hover:bg-indigo-500/25 cursor-pointer"
                  >
                    <FileCode2 className="w-3.5 h-3.5" />
                    回到编辑器 ({openTabs.length})
                  </button>
                )}
                {onOpenTerminal && effectiveNode && (
                  <button
                    disabled={!!terminalReason || !listRes}
                    onClick={() => onOpenTerminal(effectiveNode.id, effectiveNode.name, currentPath)}
                    title={terminalReason || `在 ${currentPath} 打开宿主机终端`}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs font-medium border border-emerald-200 dark:border-emerald-500/30 bg-emerald-50/70 dark:bg-emerald-500/10 hover:bg-emerald-100 dark:hover:bg-emerald-500/20 text-emerald-700 dark:text-emerald-300 cursor-pointer"
                  >
                    <Terminal className="w-3.5 h-3.5" />
                    在此处打开终端
                  </button>
                )}
                <button disabled={readOnly || !listRes || loading}
                  onClick={() => fileInputRef.current?.click()}
                  className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs font-medium bg-indigo-600 hover:bg-indigo-500 text-white cursor-pointer"
                >
                  <Upload className="w-3.5 h-3.5" />
                  上传文件
                </button>
                <button disabled={readOnly || !listRes || loading}
                  onClick={() => folderInputRef.current?.click()}
                  className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs font-medium border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                >
                  <FolderUp className="w-3.5 h-3.5" />
                  上传文件夹
                </button>
                <button disabled={readOnly || !listRes || loading}
                  onClick={() => {
                    setModalError('')
                    setModal({ kind: 'mkdir', name: '' })
                  }}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                >
                  <FolderPlus className="w-3.5 h-3.5" />
                  新建文件夹
                </button>
                <button disabled={readOnly || !listRes || loading}
                  onClick={() => {
                    setModalError('')
                    setModal({ kind: 'touch', name: '' })
                  }}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                >
                  <FilePlus2 className="w-3.5 h-3.5" />
                  新建文件
                </button>
                <button
                  onClick={() => setShowHidden((v) => !v)}
                  className={`inline-flex items-center gap-1 px-2 py-1.5 rounded-lg text-xs border cursor-pointer ${
                    showHidden
                      ? 'border-zinc-300 dark:border-zinc-700 bg-zinc-100 dark:bg-zinc-800'
                      : 'border-zinc-200 dark:border-zinc-800 text-zinc-500'
                  }`}
                  title={showHidden ? '隐藏点文件' : '显示隐藏文件'}
                >
                  {showHidden ? <Eye className="w-3.5 h-3.5" /> : <EyeOff className="w-3.5 h-3.5" />}
                </button>
              </div>
            </div>

            {/* Row 3: Contextual Batch Bar */}
            {selectedEntries.length > 0 && (
              <div className="pt-2 border-t border-zinc-200 dark:border-zinc-800 flex flex-wrap items-center justify-between gap-2">
                <div className="text-xs font-medium text-indigo-600 dark:text-indigo-400">
                  已选中 {selectedEntries.length} 项
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
                  <button
                    onClick={() =>
                      triggerDownload(
                        selectedEntries.map((x) => x.path),
                        selectedEntries.length === 1 && !selectedEntries[0].is_dir ? 'raw' : 'zip'
                      )
                    }
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md text-xs bg-zinc-900 text-white dark:bg-zinc-100 dark:text-zinc-900 cursor-pointer"
                  >
                    <Download className="w-3.5 h-3.5" />
                    下载{selectedEntries.length > 1 || selectedEntries[0]?.is_dir ? ' (.zip)' : ''}
                  </button>
                  <button
                    onClick={() =>
                      triggerDownload(
                        selectedEntries.map((x) => x.path),
                        'tar.gz'
                      )
                    }
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-xs border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                  >
                    <Archive className="w-3.5 h-3.5" />
                    .tar.gz
                  </button>
                  <button disabled={readOnly || !listRes || loading}
                    onClick={() => {
                      setModalError('')
                      setModal({ kind: 'move', entries: selectedEntries, destDir: currentPath })
                    }}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-xs border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                  >
                    <FolderInput className="w-3.5 h-3.5" />
                    移动
                  </button>
                  <button disabled={readOnly || !listRes || loading}
                    onClick={() => {
                      setModalError('')
                      setModal({ kind: 'copy', entries: selectedEntries, destDir: currentPath })
                    }}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-xs border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                  >
                    <Copy className="w-3.5 h-3.5" />
                    复制
                  </button>
                  <button disabled={readOnly || !listRes || loading}
                    onClick={() => {
                      setModalError('')
                      setModal({
                        kind: 'chmod',
                        entries: selectedEntries,
                        mode: selectedEntries[0]?.mode || '0644',
                        recursive: false,
                      })
                    }}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-xs border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
                  >
                    <Shield className="w-3.5 h-3.5" />
                    权限
                  </button>
                  <button disabled={readOnly || !listRes || loading}
                    onClick={() => {
                      setModalError('')
                      setModal({ kind: 'delete', entries: selectedEntries })
                    }}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-xs border border-rose-500/30 text-rose-600 dark:text-rose-400 hover:bg-rose-500/10 cursor-pointer"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                    删除
                  </button>
                </div>
              </div>
            )}
          </div>

          {/* Error Banner */}
          {error && (
            <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 px-4 py-3 text-xs text-rose-600 dark:text-rose-400 flex items-center gap-2">
              <AlertTriangle className="w-4 h-4 shrink-0" />
              <span>{error}</span>
            </div>
          )}

          {/* Always-on VS Code-style Split Container: Persistent Tree Sidebar (desktop) + Right Table/Editor */}
          <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/50 overflow-hidden flex h-[calc(100dvh-16rem)] sm:h-[calc(100dvh-15rem)] lg:h-[calc(100dvh-14.5rem)] min-h-[420px] lg:min-h-[520px]">
            {/* Left Persistent Directory Tree (Desktop) */}
            <div style={{ width: sidebarWidth }} className={`${treeVisible ? 'hidden xl:block' : 'hidden'} shrink-0 h-full border-r border-zinc-200 dark:border-zinc-800`}>
              <FileTreeSidebar
                treeRoot={treeRoot || listRes?.path || '/'}
                currentDir={listRes?.path || currentPath}
                activeFilePath={activeTabPath}
                rightMode={rightMode}
                dirtyPaths={dirtyPaths}
                bookmarks={listRes?.bookmarks || []}
                allowedRoots={listRes?.allowed_roots}
                showHidden={showHidden}
                treeCache={treeCache}
                loadingDirs={loadingDirs}
                expandedDirs={expandedDirs}
                onChangeRoot={handleChangeTreeRoot}
                onToggleExpand={handleToggleExpand}
                onCollapseAll={() => setExpandedDirs(new Set())}
                onSelectDir={(dir) => {
                  setCurrentPath(dir)
                  setRightMode('table')
                }}
                onSelectFile={openFileEntry}
                onRefreshRoot={handleRefreshTree}
              />
            </div>

            {/* Draggable Split Resizer (Desktop) */}
            <div
              onMouseDown={(e) => {
                resizingRef.current = { startX: e.clientX, startW: sidebarWidth }
                document.body.style.cursor = 'col-resize'
                document.body.style.userSelect = 'none'
              }}
              title="拖动调整目录树宽度"
              className={`${treeVisible ? 'hidden xl:block' : 'hidden'} w-1 bg-transparent hover:bg-indigo-500/60 active:bg-indigo-500 cursor-col-resize shrink-0 transition-colors`}
            />

            {/* Right Main Workspace: Multi-Tab Monaco Editor OR Directory File Table */}
            {rightMode === 'editor' && openTabs.length > 0 ? (
              <FileEditorPane
                onSavingChange={setSavingFile}
                policyReadOnly={readOnly}
                nodeId={activeNodeId}
                tabs={openTabs}
                activePath={activeTabPath}
                dark={dark}
                onSelectTab={setActiveTabPath}
                onCloseTab={handleCloseTab}
                onShowTable={() => setRightMode('table')}
                onLoadTabContent={loadTabContent}
                onAllowMedia={(p) =>
                  setOpenTabs((prev) =>
                    prev.map((t) =>
                      t.entry.path === p ? { ...t, state: 'ready', mediaAllowed: true } : t
                    )
                  )
                }
                onChangeContent={(p, val) =>
                  setOpenTabs((prev) =>
                    prev.map((t) => (t.entry.path === p ? { ...t, content: val } : t))
                  )
                }
                onMarkSaved={(p, saved) =>
                  setOpenTabs((prev) =>
                    prev.map((t) =>
                      t.entry.path === p
                        ? { ...t, savedContent: saved }
                        : t
                    )
                  )
                }
                onSaved={() => loadDirectory(currentPath)}
              />
            ) : (
            <div className="flex-1 min-w-0 h-full flex flex-col overflow-hidden">
              {/* Mobile Compact File List */}
              <div className="md:hidden flex-1 overflow-y-auto">
                <div className="sticky top-0 z-10 px-3 py-2 border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50/95 dark:bg-zinc-900/95 backdrop-blur flex items-center justify-between gap-2 text-xs text-zinc-500 dark:text-zinc-400">
                  <label className="inline-flex items-center gap-2 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={allSelected}
                      onChange={toggleSelectAll}
                      className="rounded cursor-pointer"
                    />
                    <span>全选</span>
                  </label>
                  <div className="flex items-center gap-2.5">
                    <button
                      type="button"
                      onClick={() => toggleSort('name')}
                      className={`cursor-pointer ${sortField === 'name' ? 'text-indigo-600 dark:text-indigo-400 font-medium' : ''}`}
                    >
                      名称 {sortField === 'name' ? (sortAsc ? '↑' : '↓') : ''}
                    </button>
                    <button
                      type="button"
                      onClick={() => toggleSort('size')}
                      className={`cursor-pointer ${sortField === 'size' ? 'text-indigo-600 dark:text-indigo-400 font-medium' : ''}`}
                    >
                      大小 {sortField === 'size' ? (sortAsc ? '↑' : '↓') : ''}
                    </button>
                    <button
                      type="button"
                      onClick={() => toggleSort('mod_time')}
                      className={`cursor-pointer ${sortField === 'mod_time' ? 'text-indigo-600 dark:text-indigo-400 font-medium' : ''}`}
                    >
                      时间 {sortField === 'mod_time' ? (sortAsc ? '↑' : '↓') : ''}
                    </button>
                  </div>
                </div>

                {loading && !listRes ? (
                  <div className="py-12 text-center text-xs text-zinc-500">
                    <Loader2 className="w-5 h-5 animate-spin inline mr-2" />
                    加载目录中…
                  </div>
                ) : visibleEntries.length === 0 ? (
                  <div className="py-12 px-4 text-center text-xs text-zinc-500">
                    {emptyLabel}
                  </div>
                ) : (
                  <div className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
                    {visibleEntries.map((entry) => {
                      const checked = selectedPaths.has(entry.path)
                      return (
                        <div
                          key={entry.path}
                          className={`flex items-center gap-2.5 px-3 py-2.5 transition-colors ${
                            checked
                              ? 'bg-indigo-500/8 dark:bg-indigo-500/12'
                              : 'active:bg-zinc-50 dark:active:bg-zinc-800/40'
                          }`}
                        >
                          <input
                            type="checkbox"
                            checked={checked}
                            onChange={() => toggleSelect(entry.path)}
                            className="rounded cursor-pointer shrink-0"
                          />
                          <button
                            type="button"
                            onClick={() => {
                              if (entry.is_dir) {
                                setCurrentPath(entry.path)
                              } else {
                                openFileEntry(entry)
                              }
                            }}
                            className="flex-1 min-w-0 flex items-center gap-2.5 text-left cursor-pointer"
                          >
                            {fileIcon(entry)}
                            <div className="min-w-0 flex-1">
                              <div className="text-xs font-medium text-zinc-900 dark:text-zinc-100 truncate">
                                {entry.name}
                              </div>
                              <div className="text-[10px] font-mono text-zinc-400 flex items-center gap-2 mt-0.5">
                                <span>{entry.is_dir ? '目录' : formatBytes(entry.size)}</span>
                                <span>{entry.mode}</span>
                                <span className="truncate">{formatModTime(entry.mod_time)}</span>
                              </div>
                            </div>
                          </button>
                          <button
                            type="button"
                            onClick={() => setMobileActionEntry(entry)}
                            aria-label={`更多操作 ${entry.name}`}
                            className="p-1.5 rounded-lg text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer shrink-0"
                          >
                            <MoreVertical className="w-4 h-4" />
                          </button>
                        </div>
                      )
                    })}
                  </div>
                )}
              </div>

              {/* Desktop Table */}
              <div className="hidden md:block flex-1 overflow-auto">
              <table className="w-full text-left border-collapse text-xs">
                <thead>
                  <tr className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50/80 dark:bg-zinc-900/80 text-zinc-500 dark:text-zinc-400">
                    <th className="w-9 px-3 py-2.5">
                      <input
                        type="checkbox"
                        checked={allSelected}
                        onChange={toggleSelectAll}
                        className="rounded cursor-pointer"
                      />
                    </th>
                    <th className="px-3 py-2.5 font-medium">
                      <button
                        onClick={() => toggleSort('name')}
                        className="hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer"
                      >
                        名称 {sortField === 'name' ? (sortAsc ? '↑' : '↓') : ''}
                      </button>
                    </th>
                    <th className="px-3 py-2.5 font-medium w-24 text-right whitespace-nowrap">
                      <button
                        onClick={() => toggleSort('size')}
                        className="hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer"
                      >
                        大小 {sortField === 'size' ? (sortAsc ? '↑' : '↓') : ''}
                      </button>
                    </th>
                    <th className="px-3 py-2.5 font-medium w-24 whitespace-nowrap">权限</th>
                    <th className="px-3 py-2.5 font-medium w-28 whitespace-nowrap">属主</th>
                    <th className="px-3 py-2.5 font-medium w-36 whitespace-nowrap">
                      <button
                        onClick={() => toggleSort('mod_time')}
                        className="hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer"
                      >
                        修改时间 {sortField === 'mod_time' ? (sortAsc ? '↑' : '↓') : ''}
                      </button>
                    </th>
                    <th className="px-3 py-2.5 font-medium w-44 text-right whitespace-nowrap">
                      操作
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/70">
                  {loading && !listRes ? (
                    <tr>
                      <td colSpan={7} className="py-12 text-center text-zinc-500">
                        <Loader2 className="w-5 h-5 animate-spin inline mr-2" />
                        加载目录中…
                      </td>
                    </tr>
                  ) : visibleEntries.length === 0 ? (
                    <tr>
                      <td colSpan={7} className="py-12 text-center text-zinc-500">
                        {emptyLabel}
                      </td>
                    </tr>
                  ) : (
                    visibleEntries.map((entry) => {
                      const checked = selectedPaths.has(entry.path)
                      return (
                        <tr
                          key={entry.path}
                          className={`group transition-colors ${
                            checked
                              ? 'bg-indigo-500/8 dark:bg-indigo-500/12'
                              : 'hover:bg-zinc-50 dark:hover:bg-zinc-800/40'
                          }`}
                        >
                          <td className="px-3 py-2">
                            <input
                              type="checkbox"
                              checked={checked}
                              onChange={() => toggleSelect(entry.path)}
                              className="rounded cursor-pointer"
                            />
                          </td>
                          <td className="px-3 py-2 max-w-md">
                            <button
                              type="button"
                              onClick={() => {
                                if (entry.is_dir) {
                                  setCurrentPath(entry.path)
                                } else {
                                  openFileEntry(entry)
                                }
                              }}
                              className="flex items-center gap-2 text-left min-w-0 max-w-full hover:text-indigo-600 dark:hover:text-indigo-400 cursor-pointer"
                            >
                              {fileIcon(entry)}
                              <span className="truncate font-medium">{entry.name}</span>
                              {entry.is_symlink && (
                                <span
                                  className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800 text-zinc-500 shrink-0 font-mono"
                                  title={`-> ${entry.link_target}`}
                                >
                                  <Link2 className="w-2.5 h-2.5" />
                                  {entry.link_target}
                                </span>
                              )}
                            </button>
                          </td>
                          <td className="px-3 py-2 text-right font-mono text-zinc-500 dark:text-zinc-400 whitespace-nowrap">
                            {entry.is_dir ? '—' : formatBytes(entry.size)}
                          </td>
                          <td className="px-3 py-2 whitespace-nowrap">
                            <button disabled={readOnly || !listRes || loading}
                              onClick={() => {
                                setModalError('')
                                setModal({
                                  kind: 'chmod',
                                  entries: [entry],
                                  mode: entry.mode,
                                  recursive: false,
                                })
                              }}
                              title={`${entry.perm}（点击修改权限）`}
                              className="font-mono text-[11px] px-1.5 py-0.5 rounded bg-zinc-100 dark:bg-zinc-800/80 hover:bg-indigo-500/15 hover:text-indigo-600 dark:hover:text-indigo-400 text-zinc-600 dark:text-zinc-300 cursor-pointer"
                            >
                              {entry.mode}
                            </button>
                          </td>
                          <td className="px-3 py-2 font-mono text-[11px] text-zinc-500 dark:text-zinc-400 whitespace-nowrap">
                            {entry.owner || '-'}
                            {entry.group ? `:${entry.group}` : ''}
                          </td>
                          <td className="px-3 py-2 font-mono text-[11px] text-zinc-500 dark:text-zinc-400 whitespace-nowrap">
                            {formatModTime(entry.mod_time)}
                          </td>
                          <td className="px-3 py-2 text-right whitespace-nowrap">
                            <div className="inline-flex items-center gap-0.5 opacity-80 group-hover:opacity-100">
                              <button
                                onClick={() =>
                                  triggerDownload([entry.path], entry.is_dir ? 'zip' : 'raw')
                                }
                                title={entry.is_dir ? '打包下载 (.zip)' : '下载文件'}
                                className="p-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-700 text-zinc-600 dark:text-zinc-300 cursor-pointer"
                              >
                                <Download className="w-3.5 h-3.5" />
                              </button>
                              {entry.is_dir && (
                                <button
                                  onClick={() => triggerDownload([entry.path], 'tar.gz')}
                                  title="打包下载 (.tar.gz)"
                                  className="p-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-700 text-zinc-600 dark:text-zinc-300 cursor-pointer"
                                >
                                  <Archive className="w-3.5 h-3.5" />
                                </button>
                              )}
                              {!entry.is_dir && isExtractable(entry.name) && (
                                <button disabled={readOnly || !listRes || loading}
                                  onClick={() => {
                                    setModalError('')
                                    setModal({
                                      kind: 'extract',
                                      entry,
                                      destDir: currentPath,
                                    })
                                  }}
                                  title="在线解压"
                                  className="p-1 rounded hover:bg-purple-500/15 text-purple-600 dark:text-purple-400 cursor-pointer"
                                >
                                  <FileArchive className="w-3.5 h-3.5" />
                                </button>
                              )}
                              <button disabled={readOnly || !listRes || loading}
                                onClick={() => {
                                  setModalError('')
                                  setModal({
                                    kind: 'rename',
                                    entry,
                                    newName: entry.name,
                                  })
                                }}
                                title="重命名"
                                className="p-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-700 text-zinc-600 dark:text-zinc-300 cursor-pointer"
                              >
                                <Pencil className="w-3.5 h-3.5" />
                              </button>
                              <button disabled={readOnly || !listRes || loading}
                                onClick={() => {
                                  setModalError('')
                                  setModal({
                                    kind: 'move',
                                    entries: [entry],
                                    destDir: currentPath,
                                  })
                                }}
                                title="移动"
                                className="p-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-700 text-zinc-600 dark:text-zinc-300 cursor-pointer"
                              >
                                <FolderInput className="w-3.5 h-3.5" />
                              </button>
                              <button disabled={readOnly || !listRes || loading}
                                onClick={() => {
                                  setModalError('')
                                  setModal({
                                    kind: 'copy',
                                    entries: [entry],
                                    destDir: currentPath,
                                  })
                                }}
                                title="复制"
                                className="p-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-700 text-zinc-600 dark:text-zinc-300 cursor-pointer"
                              >
                                <Copy className="w-3.5 h-3.5" />
                              </button>
                              <button disabled={readOnly || !listRes || loading}
                                onClick={() => {
                                  setModalError('')
                                  setModal({ kind: 'delete', entries: [entry] })
                                }}
                                title="删除"
                                className="p-1 rounded hover:bg-rose-500/15 text-rose-600 dark:text-rose-400 cursor-pointer"
                              >
                                <Trash2 className="w-3.5 h-3.5" />
                              </button>
                            </div>
                          </td>
                        </tr>
                      )
                    })
                  )}
                </tbody>
              </table>
            </div>
            <div className="px-3 py-2 border-t border-zinc-200 dark:border-zinc-800 bg-zinc-50/60 dark:bg-zinc-900/40 text-[11px] text-zinc-500 flex items-center justify-between shrink-0">
              <span>共 {visibleEntries.length} 项</span>
              <span className="hidden sm:inline">提示：支持将本地文件或整个文件夹直接拖入页面上传</span>
            </div>
          </div>
          )}
          </div>
        </>
      )}

      {/* Upload Queue Floating Panel */}
      {uploads.length > 0 && (
        <div className="fixed bottom-4 right-4 z-40 w-96 max-w-[calc(100vw-2rem)] rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-950 shadow-2xl overflow-hidden">
          <div className="px-3.5 py-2 border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 flex items-center justify-between text-xs font-medium">
            <span>
              上传队列 ({uploads.filter((u) => u.status === 'done').length}/{uploads.length})
            </span>
            <button
              onClick={() => setUploads((prev) => prev.filter((u) => u.status === 'uploading' || u.status === 'queued'))}
              className="text-[11px] text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100 cursor-pointer"
            >
              清理已完成
            </button>
          </div>
          <div className="max-h-56 overflow-y-auto divide-y divide-zinc-100 dark:divide-zinc-800/70">
            {uploads.map((u) => {
              const pct = u.size > 0 ? Math.min(100, Math.round((u.loaded / u.size) * 100)) : u.status === 'done' ? 100 : 0
              return (
                <div key={u.id} className="px-3.5 py-2 text-xs space-y-1">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-mono truncate" title={u.relPath}>
                      {u.relPath}
                    </span>
                    <div className="flex items-center gap-1.5 shrink-0">
                      <span className="text-[11px] text-zinc-500">
                        {u.status === 'done'
                          ? '完成'
                          : u.status === 'error'
                            ? '失败'
                            : u.status === 'aborted'
                              ? '已取消'
                              : `${pct}%`}
                      </span>
                      {u.abort && (
                        <button
                          onClick={u.abort}
                          className="p-0.5 rounded hover:bg-zinc-200 dark:hover:bg-zinc-800 text-zinc-400 cursor-pointer"
                          title="取消上传"
                        >
                          <X className="w-3 h-3" />
                        </button>
                      )}
                    </div>
                  </div>
                  <div className="h-1.5 rounded-full bg-zinc-100 dark:bg-zinc-800 overflow-hidden">
                    <div
                      className={`h-full transition-all ${
                        u.status === 'error'
                          ? 'bg-rose-500'
                          : u.status === 'done'
                            ? 'bg-emerald-500'
                            : 'bg-indigo-500'
                      }`}
                      style={{ width: `${pct}%` }}
                    />
                  </div>
                  {u.error && <div className="text-[11px] text-rose-500 truncate">{u.error}</div>}
                </div>
              )
            })}
          </div>
        </div>
      )}

      {/* Mobile Directory Tree Drawer */}
      {mobileTreeOpen && (
        <Dialog aria-label="目录树" onDismiss={() => setMobileTreeOpen(false)} className="fixed inset-0 z-50 xl:hidden flex">
          <div
            className="fixed inset-0 bg-black/50 backdrop-blur-[1px]"
            onClick={() => setMobileTreeOpen(false)}
          />
          <div className="relative z-10 w-72 max-w-[85vw] h-full bg-white dark:bg-zinc-950 border-r border-zinc-200 dark:border-zinc-800 shadow-2xl flex flex-col pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)]">
            <div className="h-11 px-3 border-b border-zinc-200 dark:border-zinc-800 flex items-center justify-between shrink-0">
              <span className="text-xs font-semibold flex items-center gap-1.5">
                <FolderTree className="w-3.5 h-3.5 text-indigo-500" />
                目录树
              </span>
              <button
                type="button"
                onClick={() => setMobileTreeOpen(false)}
                className="p-1 rounded-lg hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500 cursor-pointer"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
            <div className="flex-1 min-h-0">
              <FileTreeSidebar
                treeRoot={treeRoot || listRes?.path || '/'}
                currentDir={listRes?.path || currentPath}
                activeFilePath={activeTabPath}
                rightMode={rightMode}
                dirtyPaths={dirtyPaths}
                bookmarks={listRes?.bookmarks || []}
                allowedRoots={listRes?.allowed_roots}
                showHidden={showHidden}
                treeCache={treeCache}
                loadingDirs={loadingDirs}
                expandedDirs={expandedDirs}
                onChangeRoot={handleChangeTreeRoot}
                onToggleExpand={handleToggleExpand}
                onCollapseAll={() => setExpandedDirs(new Set())}
                onSelectDir={(dir) => {
                  setCurrentPath(dir)
                  setRightMode('table')
                  setMobileTreeOpen(false)
                }}
                onSelectFile={(entry) => {
                  openFileEntry(entry)
                  setMobileTreeOpen(false)
                }}
                onRefreshRoot={handleRefreshTree}
              />
            </div>
          </div>
        </Dialog>
      )}

      {/* Mobile Entry Action Sheet */}
      {mobileActionEntry && (
        <Dialog aria-label="文件操作" onDismiss={() => setMobileActionEntry(null)}
          className="fixed inset-0 z-50 md:hidden bg-black/50 flex items-end justify-center"
          onClick={() => setMobileActionEntry(null)}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-lg rounded-t-2xl border-t border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-950 shadow-2xl p-4 pb-[calc(1rem+env(safe-area-inset-bottom))] space-y-2"
          >
            <div className="flex items-center justify-between gap-2 pb-2 border-b border-zinc-100 dark:border-zinc-800">
              <div className="flex items-center gap-2 min-w-0">
                {fileIcon(mobileActionEntry)}
                <div className="min-w-0">
                  <div className="text-xs font-semibold truncate">{mobileActionEntry.name}</div>
                  <div className="text-[10px] font-mono text-zinc-400">
                    {mobileActionEntry.is_dir ? '目录' : formatBytes(mobileActionEntry.size)} ·{' '}
                    {mobileActionEntry.mode}
                  </div>
                </div>
              </div>
              <button
                type="button"
                onClick={() => setMobileActionEntry(null)}
                className="p-1.5 rounded-lg text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
              >
                <X className="w-4 h-4" />
              </button>
            </div>

            <div className="grid grid-cols-2 gap-2 text-xs pt-1">
              <button
                type="button"
                onClick={() => {
                  triggerDownload(
                    [mobileActionEntry.path],
                    mobileActionEntry.is_dir ? 'zip' : 'raw'
                  )
                  setMobileActionEntry(null)
                }}
                className="flex items-center gap-2 px-3 py-2.5 rounded-xl border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-900 cursor-pointer"
              >
                <Download className="w-4 h-4 text-zinc-500" />
                <span>{mobileActionEntry.is_dir ? '下载 (.zip)' : '下载文件'}</span>
              </button>

              {mobileActionEntry.is_dir && (
                <button
                  type="button"
                  onClick={() => {
                    triggerDownload([mobileActionEntry.path], 'tar.gz')
                    setMobileActionEntry(null)
                  }}
                  className="flex items-center gap-2 px-3 py-2.5 rounded-xl border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-900 cursor-pointer"
                >
                  <Archive className="w-4 h-4 text-zinc-500" />
                  <span>下载 (.tar.gz)</span>
                </button>
              )}

              {!mobileActionEntry.is_dir && isExtractable(mobileActionEntry.name) && (
                <button disabled={readOnly || !listRes || loading}
                  type="button"
                  onClick={() => {
                    const entry = mobileActionEntry
                    setMobileActionEntry(null)
                    setModalError('')
                    setModal({ kind: 'extract', entry, destDir: currentPath })
                  }}
                  className="flex items-center gap-2 px-3 py-2.5 rounded-xl border border-purple-500/30 text-purple-600 dark:text-purple-400 hover:bg-purple-500/10 cursor-pointer"
                >
                  <FileArchive className="w-4 h-4" />
                  <span>在线解压</span>
                </button>
              )}

              <button disabled={readOnly || !listRes || loading}
                type="button"
                onClick={() => {
                  const entry = mobileActionEntry
                  setMobileActionEntry(null)
                  setModalError('')
                  setModal({ kind: 'rename', entry, newName: entry.name })
                }}
                className="flex items-center gap-2 px-3 py-2.5 rounded-xl border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-900 cursor-pointer"
              >
                <Pencil className="w-4 h-4 text-zinc-500" />
                <span>重命名</span>
              </button>

              <button disabled={readOnly || !listRes || loading}
                type="button"
                onClick={() => {
                  const entry = mobileActionEntry
                  setMobileActionEntry(null)
                  setModalError('')
                  setModal({ kind: 'move', entries: [entry], destDir: currentPath })
                }}
                className="flex items-center gap-2 px-3 py-2.5 rounded-xl border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-900 cursor-pointer"
              >
                <FolderInput className="w-4 h-4 text-zinc-500" />
                <span>移动</span>
              </button>

              <button disabled={readOnly || !listRes || loading}
                type="button"
                onClick={() => {
                  const entry = mobileActionEntry
                  setMobileActionEntry(null)
                  setModalError('')
                  setModal({ kind: 'copy', entries: [entry], destDir: currentPath })
                }}
                className="flex items-center gap-2 px-3 py-2.5 rounded-xl border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-900 cursor-pointer"
              >
                <Copy className="w-4 h-4 text-zinc-500" />
                <span>复制</span>
              </button>

              <button disabled={readOnly || !listRes || loading}
                type="button"
                onClick={() => {
                  const entry = mobileActionEntry
                  setMobileActionEntry(null)
                  setModalError('')
                  setModal({
                    kind: 'chmod',
                    entries: [entry],
                    mode: entry.mode,
                    recursive: false,
                  })
                }}
                className="flex items-center gap-2 px-3 py-2.5 rounded-xl border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-900 cursor-pointer"
              >
                <Shield className="w-4 h-4 text-zinc-500" />
                <span>修改权限</span>
              </button>

              <button disabled={readOnly || !listRes || loading}
                type="button"
                onClick={() => {
                  const entry = mobileActionEntry
                  setMobileActionEntry(null)
                  setModalError('')
                  setModal({ kind: 'delete', entries: [entry] })
                }}
                className="flex items-center gap-2 px-3 py-2.5 rounded-xl border border-rose-500/30 text-rose-600 dark:text-rose-400 hover:bg-rose-500/10 cursor-pointer"
              >
                <Trash2 className="w-4 h-4" />
                <span>删除</span>
              </button>
            </div>
          </div>
        </Dialog>
      )}

      {/* Action Modals */}
      {modal && (
        <Dialog aria-label="修改文件" onDismiss={() => !modalBusy && setModal(null)} className="fixed inset-0 z-50 bg-black/50 flex items-center justify-center p-4">
          <form
            onSubmit={handleModalSubmit}
            className="w-full max-w-md max-h-[90dvh] overflow-y-auto rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-950 shadow-2xl"
          >
            <div className="px-4 py-3 border-b border-zinc-200 dark:border-zinc-800 flex items-center justify-between">
              <div className="font-semibold text-sm">
                {modal.kind === 'mkdir' && '新建文件夹'}
                {modal.kind === 'touch' && '新建空文件'}
                {modal.kind === 'rename' && '重命名'}
                {modal.kind === 'move' && `移动 ${modal.entries.length} 项`}
                {modal.kind === 'copy' && `复制 ${modal.entries.length} 项`}
                {modal.kind === 'chmod' && `修改权限 (${modal.entries.length} 项)`}
                {modal.kind === 'extract' && `在线解压 ${modal.entry.name}`}
                {modal.kind === 'delete' && `确认删除 ${modal.entries.length} 项`}
              </div>
              <button
                type="button"
                onClick={() => setModal(null)}
                className="p-1 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500 cursor-pointer"
              >
                <X className="w-4 h-4" />
              </button>
            </div>

            <div className="p-4 space-y-3 text-xs">
              {(modal.kind === 'mkdir' || modal.kind === 'touch') && (
                <div>
                  <label className="block mb-1 text-zinc-500">
                    在 <span className="font-mono">{currentPath}</span> 下创建名称
                  </label>
                  <input
                    autoFocus
                    value={modal.name}
                    onChange={(e) => setModal({ ...modal, name: e.target.value })}
                    placeholder={modal.kind === 'mkdir' ? 'new-folder' : 'notes.txt'}
                    className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 font-mono text-xs focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
                  />
                </div>
              )}

              {modal.kind === 'rename' && (
                <div>
                  <label className="block mb-1 text-zinc-500">新名称</label>
                  <input
                    autoFocus
                    value={modal.newName}
                    onChange={(e) => setModal({ ...modal, newName: e.target.value })}
                    className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 font-mono text-xs focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
                  />
                </div>
              )}

              {(modal.kind === 'move' || modal.kind === 'copy' || modal.kind === 'extract') && (
                <div className="space-y-2">
                  <label className="block text-zinc-500">目标目录（绝对路径）</label>
                  <input
                    autoFocus
                    value={modal.destDir}
                    onChange={(e) => setModal({ ...modal, destDir: e.target.value })}
                    className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 font-mono text-xs focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
                  />
                  {listRes?.bookmarks && listRes.bookmarks.length > 0 && (
                    <div className="flex flex-wrap gap-1">
                      {listRes.bookmarks.map((bm) => (
                        <button
                          key={bm.path}
                          type="button"
                          onClick={() => setModal({ ...modal, destDir: bm.path })}
                          className="px-2 py-0.5 rounded border border-zinc-200 dark:border-zinc-800 font-mono text-[11px] hover:border-indigo-400 cursor-pointer"
                        >
                          {bm.path}
                        </button>
                      ))}
                    </div>
                  )}
                </div>
              )}

              {modal.kind === 'chmod' && (
                <div className="space-y-2.5">
                  <div>
                    <label className="block mb-1 text-zinc-500">八进制权限值（如 0644 / 0755）</label>
                    <input
                      autoFocus
                      value={modal.mode}
                      onChange={(e) => setModal({ ...modal, mode: e.target.value })}
                      className="w-full rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 px-3 py-2 font-mono text-xs focus:outline-none focus:ring-2 focus:ring-indigo-500/40"
                    />
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {['0644', '0755', '0600', '0700', '0775'].map((preset) => (
                      <button
                        key={preset}
                        type="button"
                        onClick={() => setModal({ ...modal, mode: preset })}
                        className={`px-2 py-1 rounded border font-mono text-[11px] cursor-pointer ${
                          modal.mode === preset
                            ? 'bg-indigo-600 text-white border-indigo-600'
                            : 'border-zinc-200 dark:border-zinc-800 hover:border-indigo-400'
                        }`}
                      >
                        {preset}
                      </button>
                    ))}
                  </div>
                  {modal.entries.some((x) => x.is_dir) && (
                    <label className="flex items-center gap-2 text-zinc-600 dark:text-zinc-300 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={modal.recursive}
                        onChange={(e) => setModal({ ...modal, recursive: e.target.checked })}
                        className="rounded"
                      />
                      递归应用到目录内所有子文件/子目录
                    </label>
                  )}
                </div>
              )}

              {modal.kind === 'delete' && (
                <div className="space-y-2">
                  <div className="text-rose-600 dark:text-rose-400 font-medium">
                    此操作不可撤销，确定永久删除以下路径吗？
                  </div>
                  <div className="max-h-40 overflow-y-auto rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-900 p-2 space-y-1 font-mono text-[11px]">
                    {modal.entries.map((x) => (
                      <div key={x.path} className="truncate">
                        {x.is_dir ? '📁 ' : '📄 '}
                        {x.path}
                      </div>
                    ))}
                  </div>
                </div>
              )}

              {modalError && (
                <div className="rounded-lg bg-rose-500/10 border border-rose-500/30 px-3 py-2 text-rose-600 dark:text-rose-400">
                  {modalError}
                </div>
              )}
            </div>

            <div className="px-4 py-3 border-t border-zinc-200 dark:border-zinc-800 bg-zinc-50/70 dark:bg-zinc-900/50 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setModal(null)}
                className="px-3 py-1.5 rounded-lg text-xs border border-zinc-200 dark:border-zinc-800 hover:bg-zinc-100 dark:hover:bg-zinc-800 cursor-pointer"
              >
                取消
              </button>
              <button
                type="submit"
                disabled={modalBusy}
                className={`inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg text-xs font-medium text-white disabled:opacity-50 cursor-pointer ${
                  modal.kind === 'delete'
                    ? 'bg-rose-600 hover:bg-rose-500'
                    : 'bg-indigo-600 hover:bg-indigo-500'
                }`}
              >
                {modalBusy && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
                {modal.kind === 'delete' ? '确认删除' : '确定'}
              </button>
            </div>
          </form>
        </Dialog>
      )}
    </div>
  )
}
