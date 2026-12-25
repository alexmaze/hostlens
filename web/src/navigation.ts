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

export const singleNodeTab = (tab: NavTab) => tab === 'host' || tab === 'cron' || tab === 'files'

export const searchHints: Record<NavTab, string> = {
  nodes: '搜索服务器、分组、标签',
  overview: '搜索项目、容器、备注',
  domains: '搜索域名、上游、项目',
  dns: '搜索域名或解析记录',
  subhub: '搜索订阅、设备或节点',
  containers: '搜索容器、镜像、端口',
  host: '搜索进程、服务或端口',
  cron: '搜索任务、命令或用户',
  files: '搜索当前目录',
}
