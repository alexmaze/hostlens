import {
  Box,
  Clock,
  Cloud,
  FolderOpen,
  Globe,
  HardDrive,
  LayoutGrid,
  Network,
  Server,
  type LucideIcon,
} from 'lucide-react'
import type { NavTab } from './types'

type NavScope = 'global' | 'node'

export const navigation: Record<NavTab, { scope: NavScope; label: string; icon: LucideIcon }> = {
  nodes: { scope: 'global', label: '服务器总览', icon: HardDrive },
  dns: { scope: 'global', label: '云解析 DNS', icon: Cloud },
  subhub: { scope: 'global', label: '代理订阅', icon: Network },
  overview: { scope: 'node', label: '服务全景', icon: LayoutGrid },
  domains: { scope: 'node', label: '域名与反代', icon: Globe },
  containers: { scope: 'node', label: '全部容器', icon: Box },
  host: { scope: 'node', label: '宿主机服务与端口', icon: Server },
  cron: { scope: 'node', label: '定时任务', icon: Clock },
  files: { scope: 'node', label: '文件管理', icon: FolderOpen },
}

const tabs = Object.keys(navigation) as NavTab[]
export const globalTabs = tabs.filter((tab) => navigation[tab].scope === 'global')
export const nodeTabs = tabs.filter((tab) => navigation[tab].scope === 'node')
