import { useState } from 'react'
import {
  ArrowUp,
  ChevronDown,
  ChevronRight,
  ChevronsDownUp,
  Crosshair,
  File,
  FileArchive,
  FileCode2,
  FileImage,
  FileText,
  Folder,
  FolderOpen,
  Loader2,
  RefreshCw,
} from 'lucide-react'
import type { FileBookmark, FileEntry } from '../types'

interface FileTreeSidebarProps {
  treeRoot: string
  currentDir: string
  activeFilePath: string
  rightMode: 'table' | 'editor'
  dirtyPaths: Set<string>
  bookmarks: FileBookmark[]
  allowedRoots?: string[]
  showHidden: boolean
  treeCache: Record<string, FileEntry[]>
  loadingDirs: Set<string>
  expandedDirs: Set<string>
  onChangeRoot: (newRoot: string) => void
  onToggleExpand: (dirPath: string) => void
  onCollapseAll: () => void
  onSelectDir: (dirPath: string) => void
  onSelectFile: (entry: FileEntry) => void
  onRefreshRoot: () => void
}

function treeFileIcon(entry: FileEntry, expanded: boolean) {
  if (entry.is_dir) {
    return expanded ? (
      <FolderOpen className="w-3.5 h-3.5 text-amber-500 shrink-0" />
    ) : (
      <Folder className="w-3.5 h-3.5 text-amber-500 shrink-0" />
    )
  }
  const ext = (entry.ext || '').toLowerCase()
  if (['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'ico', 'bmp'].includes(ext)) {
    return <FileImage className="w-3.5 h-3.5 text-emerald-500 shrink-0" />
  }
  if (['zip', 'gz', 'tgz', 'tar', 'bz2', 'xz', '7z', 'rar'].includes(ext)) {
    return <FileArchive className="w-3.5 h-3.5 text-purple-500 shrink-0" />
  }
  if (
    [
      'ts', 'tsx', 'js', 'jsx', 'go', 'py', 'rs', 'sh', 'bash', 'yml', 'yaml', 'json',
      'toml', 'ini', 'conf', 'service', 'sql', 'html', 'css', 'xml', 'c', 'cpp', 'h',
      'java', 'php', 'rb', 'env',
    ].includes(ext) ||
    ['dockerfile', 'makefile', 'caddyfile'].includes(entry.name.toLowerCase())
  ) {
    return <FileCode2 className="w-3.5 h-3.5 text-indigo-500 shrink-0" />
  }
  if (['txt', 'md', 'log', 'csv'].includes(ext)) {
    return <FileText className="w-3.5 h-3.5 text-sky-500 shrink-0" />
  }
  return <File className="w-3.5 h-3.5 text-zinc-400 shrink-0" />
}

function parentPath(p: string): string | null {
  if (!p || p === '/') return null
  const clean = p.replace(/\/+$/, '')
  const idx = clean.lastIndexOf('/')
  if (idx <= 0) return '/'
  return clean.slice(0, idx)
}

function isWithinAllowed(path: string, allowedRoots?: string[]): boolean {
  if (!allowedRoots || allowedRoots.length === 0) return true
  return allowedRoots.some((r) => {
    if (r === '/') return path.startsWith('/')
    return path === r || path.startsWith(r + '/')
  })
}

export function FileTreeSidebar({
  treeRoot,
  currentDir,
  activeFilePath,
  rightMode,
  dirtyPaths,
  bookmarks,
  allowedRoots,
  showHidden,
  treeCache,
  loadingDirs,
  expandedDirs,
  onChangeRoot,
  onToggleExpand,
  onCollapseAll,
  onSelectDir,
  onSelectFile,
  onRefreshRoot,
}: FileTreeSidebarProps) {
  const [editingRoot, setEditingRoot] = useState(false)
  const [rootInput, setRootInput] = useState(treeRoot)

  const upRoot = parentPath(treeRoot)
  const canGoUpRoot = !!upRoot && isWithinAllowed(upRoot, allowedRoots)
  const rootEntries = (treeCache[treeRoot] || []).filter(
    (e) => showHidden || !e.name.startsWith('.')
  )
  const isRootLoading = loadingDirs.has(treeRoot)

  const renderNodes = (entries: FileEntry[], depth: number) => {
    return entries.map((entry) => {
      const isExpanded = entry.is_dir && expandedDirs.has(entry.path)
      const isLoading = entry.is_dir && loadingDirs.has(entry.path)
      const isSelectedDir =
        entry.is_dir && rightMode === 'table' && currentDir === entry.path
      const isSelectedFile =
        !entry.is_dir && rightMode === 'editor' && activeFilePath === entry.path
      const isDirty = !entry.is_dir && dirtyPaths.has(entry.path)
      const children =
        entry.is_dir && isExpanded
          ? (treeCache[entry.path] || []).filter((c) => showHidden || !c.name.startsWith('.'))
          : []

      return (
        <div key={entry.path}>
          <div
            style={{ paddingLeft: `${6 + depth * 14}px` }}
            onClick={() => {
              if (entry.is_dir) {
                onSelectDir(entry.path)
                if (!isExpanded) {
                  onToggleExpand(entry.path)
                }
              } else {
                onSelectFile(entry)
              }
            }}
            title={entry.path}
            className={`group pr-1.5 py-1 flex items-center justify-between gap-1 text-xs cursor-pointer transition-colors ${
              isSelectedFile || isSelectedDir
                ? 'bg-indigo-600/12 text-indigo-700 dark:text-indigo-300 font-medium'
                : 'text-zinc-700 dark:text-zinc-300 hover:bg-zinc-200/60 dark:hover:bg-zinc-800/70'
            }`}
          >
            <div className="flex items-center gap-1 min-w-0">
              {entry.is_dir ? (
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation()
                    onToggleExpand(entry.path)
                  }}
                  className="w-4 h-4 flex items-center justify-center rounded hover:bg-zinc-300/60 dark:hover:bg-zinc-700/70 shrink-0 text-zinc-400 cursor-pointer"
                  title={isExpanded ? '收起' : '展开'}
                >
                  {isLoading ? (
                    <Loader2 className="w-3 h-3 animate-spin" />
                  ) : isExpanded ? (
                    <ChevronDown className="w-3 h-3" />
                  ) : (
                    <ChevronRight className="w-3 h-3" />
                  )}
                </button>
              ) : (
                <span className="w-4 shrink-0" />
              )}

              {treeFileIcon(entry, isExpanded)}
              <span className="truncate">{entry.name}</span>
            </div>

            <div className="flex items-center gap-1 shrink-0">
              {isDirty && (
                <span className="w-1.5 h-1.5 rounded-full bg-amber-500" title="有未保存的更改" />
              )}
              {entry.is_dir && (
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation()
                    onChangeRoot(entry.path)
                  }}
                  title="将此目录设为树根"
                  className="opacity-70 lg:opacity-0 lg:group-hover:opacity-100 p-0.5 rounded hover:bg-indigo-500/15 text-zinc-400 hover:text-indigo-600 dark:hover:text-indigo-400 transition-opacity cursor-pointer"
                >
                  <Crosshair className="w-3 h-3" />
                </button>
              )}
            </div>
          </div>

          {entry.is_dir && isExpanded && (
            <div>
              {isLoading && !treeCache[entry.path] ? (
                <div
                  style={{ paddingLeft: `${24 + (depth + 1) * 14}px` }}
                  className="py-1 text-[11px] text-zinc-400 flex items-center gap-1"
                >
                  <Loader2 className="w-3 h-3 animate-spin" />
                  加载中…
                </div>
              ) : children.length === 0 ? (
                <div
                  style={{ paddingLeft: `${24 + (depth + 1) * 14}px` }}
                  className="py-0.5 text-[11px] text-zinc-400 italic"
                >
                  (空)
                </div>
              ) : (
                renderNodes(children, depth + 1)
              )}
            </div>
          )}
        </div>
      )
    })
  }

  return (
    <div className="h-full flex flex-col bg-zinc-50/80 dark:bg-zinc-900/60 select-none">
      {/* Tree Root Header */}
      <div className="p-2 border-b border-zinc-200 dark:border-zinc-800 space-y-1.5 shrink-0">
        <div className="flex items-center justify-between gap-1">
          <span className="text-[10px] font-semibold uppercase tracking-wider text-zinc-400 dark:text-zinc-500 px-0.5">
            目录树根
          </span>
          <div className="flex items-center gap-0.5">
            <button
              type="button"
              onClick={() => canGoUpRoot && upRoot && onChangeRoot(upRoot)}
              disabled={!canGoUpRoot}
              title="树根上移一级"
              className="p-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-800 text-zinc-500 disabled:opacity-30 cursor-pointer"
            >
              <ArrowUp className="w-3.5 h-3.5" />
            </button>
            <button
              type="button"
              onClick={onCollapseAll}
              title="折叠全部子目录"
              className="p-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-800 text-zinc-500 cursor-pointer"
            >
              <ChevronsDownUp className="w-3.5 h-3.5" />
            </button>
            <button
              type="button"
              onClick={onRefreshRoot}
              title="刷新目录树"
              className="p-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-800 text-zinc-500 cursor-pointer"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${isRootLoading ? 'animate-spin' : ''}`} />
            </button>
          </div>
        </div>

        {/* Root Path Switcher: Click to type or choose from bookmarks */}
        {editingRoot ? (
          <form
            onSubmit={(e) => {
              e.preventDefault()
              setEditingRoot(false)
              const next = rootInput.trim() || '/'
              onChangeRoot(next)
            }}
          >
            <input
              autoFocus
              value={rootInput}
              onChange={(e) => setRootInput(e.target.value)}
              onBlur={() => setEditingRoot(false)}
              placeholder="/path/to/root"
              className="w-full rounded-md border border-indigo-500 bg-white dark:bg-zinc-950 px-2 py-1 font-mono text-[11px] focus:outline-none"
            />
          </form>
        ) : (
          <div className="flex items-center gap-1">
            <button
              type="button"
              onClick={() => {
                setRootInput(treeRoot)
                setEditingRoot(true)
              }}
              title={`当前树根：${treeRoot}（点击手动输入路径）`}
              className="flex-1 min-w-0 text-left rounded-md border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-950 px-2 py-1 font-mono text-[11px] truncate hover:border-indigo-400 cursor-text"
            >
              {treeRoot || '/'}
            </button>
            {bookmarks.length > 0 && (
              <select
                value={bookmarks.some((b) => b.path === treeRoot) ? treeRoot : ''}
                onChange={(e) => {
                  if (e.target.value) onChangeRoot(e.target.value)
                }}
                title="快速切换常用根目录"
                className="w-7 rounded-md border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-950 py-1 text-[11px] text-zinc-500 focus:outline-none cursor-pointer"
              >
                <option value="" disabled>
                  ▾
                </option>
                {bookmarks.map((bm) => (
                  <option key={bm.path} value={bm.path}>
                    {bm.label} ({bm.path})
                  </option>
                ))}
              </select>
            )}
          </div>
        )}
      </div>

      {/* Tree Content */}
      <div className="flex-1 overflow-y-auto py-1">
        {isRootLoading && !treeCache[treeRoot] ? (
          <div className="py-8 flex items-center justify-center gap-1.5 text-xs text-zinc-400">
            <Loader2 className="w-3.5 h-3.5 animate-spin" />
            加载目录树…
          </div>
        ) : rootEntries.length === 0 ? (
          <div className="py-8 text-center text-xs text-zinc-400">当前根目录为空</div>
        ) : (
          renderNodes(rootEntries, 0)
        )}
      </div>
    </div>
  )
}
