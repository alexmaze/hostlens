import type { NodeView } from './types'

export function actionUnavailable(node: NodeView | null | undefined, action: 'host' | 'container' | 'logs') {
  if (!node) return '节点不可用'
  if (!node.online) return '节点已离线'
  if (node.is_local) return ''
  const caps = node.capabilities || []
  const modern = caps.includes('verified_tls_v1')
  if (action === 'logs') return !modern || caps.includes('container_logs') ? '' : '未授权容器日志'
  const capability = modern ? (action === 'host' ? 'host_terminal' : 'docker_terminal') : 'terminal'
  return caps.includes(capability) ? '' : action === 'host' ? '未授权宿主机终端' : '未授权容器终端'
}
