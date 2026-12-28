// Run with pnpm test after installing Chromium via pnpm exec playwright install chromium.
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { chromium } from 'playwright'
import { createServer } from 'vite'

let server, browser, origin
before(async () => {
  browser = await chromium.launch()
  server = await createServer({ server: { host: '127.0.0.1', port: 0, hmr: false } })
  await server.listen()
  origin = server.resolvedUrls.local[0]
})
after(async () => {
  await browser?.close()
  await server?.close()
})

const nodes = ['local', 'remote', 'offline'].map((id, i) => ({
  id,
  name: ['上海', '广州', '北京'][i],
  is_local: !i,
  online: i !== 2,
  supports_file_manager: true,
  capabilities: ['verified_tls_v1', 'file_write', 'docker_terminal'],
  group: '',
  tags: [],
  counts: { projects: 0, domains: 0, containers: 0, running_containers: 0 },
}))

async function openConsole(t, route, overrides = {}, viewport = { width: 1366, height: 768 }) {
  const page = await browser.newPage({ viewport })
  page.setDefaultTimeout(5000)
  const errors = []
  page.on('pageerror', (error) => errors.push(error.message))
  t.after(async () => {
    await page.close()
    assert.deepEqual(errors, [])
  })
  // All data, file mutations and terminal traffic stay inside this fixture.
  await page.routeWebSocket('**/*', () => {})
  await page.route('**/*', async (request) => {
    const url = new URL(request.request().url())
    if (url.origin !== new URL(origin).origin) return request.abort()
    const path = url.pathname
    if (!path.startsWith('/api/')) return request.continue()
    if (overrides[path]) return overrides[path](request)
    const node = path.split('/')[3]
    const file = {
      path: '/srv/' + node + '.txt',
      name: node + '.txt',
      size: 5,
      mode: '0644',
      mod_time: '2026-01-01',
    }
    const json = {
      '/api/auth/status': { initialized: true, authenticated: true },
      '/api/nodes': { nodes },
      '/api/snapshot': { projects: [], containers: [], domains: [] },
      [`/api/nodes/${node}/files/list`]: { path: '/srv', entries: [file] },
      [`/api/nodes/${node}/files/read`]: { ...file, content: 'hello', is_binary: false },
      [`/api/nodes/${node}/cron`]: {
        jobs: [{ schedule: '@daily', source: 'cron', command: node + '.sh' }],
        timers: [],
      },
      [`/api/nodes/${node}/host-services`]: {
        listening_ports: [{ process: node + '.srv', port: 8080, proto: 'tcp', address: 'localhost' }],
        systemd: [],
        pm2: [],
      },
    }[path] || { data: [] }
    return request.fulfill({ json })
  })
  await page.goto(origin + '#' + route)
  return page
}

for (const [tab, endpoint, visible, delayed] of [
  ['files', 'files/list', 'local.txt', { path: '/srv', entries: [] }],
  ['cron', 'cron', 'local.sh', { jobs: [], timers: [] }],
  ['host', 'host-services', 'local.srv', { listening_ports: [], systemd: [], pm2: [] }],
]) {
  test(tab + ' ignores a late response from the previous node', async (t) => {
    const pending = Promise.withResolvers()
    const page = await openConsole(t, tab + '?node=local', {
      ['/api/nodes/remote/' + endpoint]: (route) => pending.resolve(route),
    })
    const selector = page.getByRole('combobox', { name: '选择节点' })
    const item = page.locator('main').getByText(visible, { exact: true }).last()
    await item.waitFor()
    await selector.selectOption('remote')
    const slow = await pending.promise
    assert.ok(!(await item.isVisible()))
    await selector.selectOption('local')
    await item.waitFor()
    await slow.fulfill({ json: delayed })
    await page.evaluate(
      () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)))
    )
    assert.ok(await item.isVisible())
  })
}

test('a failed save blocks navigation and keeps the file draft', async (t) => {
  const writes = []
  const page = await openConsole(t, 'files?node=local', {
    '/api/nodes/local/files/write': (r) => {
      writes.push(r.request().postDataJSON())
      return r.fulfill({ status: 503, json: { error: '写入失败' } })
    },
  })
  await page.locator('table:visible').getByText('local.txt').click()
  const editor = page.locator('textarea:visible')
  await editor.fill('draft')
  await page.getByRole('combobox', { name: '选择节点' }).selectOption('remote')
  await page.getByText('保存并继续').click()
  await page.getByText('写入失败').waitFor()
  await page.getByText('取消', { exact: true }).click()
  assert.equal(await editor.inputValue(), 'draft')
  assert.deepEqual(writes, [{ path: '/srv/local.txt', content: 'draft' }])
  assert.match(page.url(), /node=local/)
})

test('offline and container-only nodes cannot silently open a different host', async (t) => {
  const page = await openConsole(t, 'overview?node=offline')
  await page.getByText('暂无服务或项目').waitFor()
  await page.getByRole('button', { name: '打开终端' }).click()
  await page.getByText('节点已离线，请选择其他服务器').waitFor()
  assert.ok(await page.getByRole('button', { name: /广州.*未授权/ }).isDisabled())
  assert.equal(await page.getByTitle('关闭此终端').count(), 0)
})

test('filters stay on their page and history restores the node', async (t) => {
  const page = await openConsole(t, 'containers?node=remote')
  await page.locator('header input:visible').fill('no-match')
  await page.getByText('没有匹配的容器').last().waitFor()
  await page.locator('nav').getByText('文件管理').click()
  await page.locator('table:visible').getByText('remote.txt').waitFor()
  assert.equal(await page.locator('header input:visible').inputValue(), '')
  await page.goBack()
  await page.reload()
  await page.getByText('没有匹配的容器').last().waitFor()
  assert.equal(await page.locator('nav select').inputValue(), 'remote')
  assert.equal(await page.locator('header input:visible').inputValue(), 'no-match')
})

test('a failed auth check does not offer initialization', async (t) => {
  const page = await openConsole(t, 'nodes', {
    '/api/auth/status': (r) => r.fulfill({ status: 503, json: {} }),
  })
  await page.getByText('重新连接').waitFor()
  assert.equal(await page.getByText('管理员账号尚未初始化').count(), 0)
})

test('a failed note save keeps edits and the shortcut stays inside the dialog', async (t) => {
  const project = {
    id: 'web',
    name: 'web',
    node_id: 'local',
    kind: 'compose',
    status: 'running',
    config_files: [],
    domains: [],
    containers: [],
    host_ports: [],
    meta: { note: '', tags: [], links: [] },
  }
  const page = await openConsole(t, 'overview', {
    '/api/snapshot': (r) => r.fulfill({ json: { projects: [project], domains: [], containers: [] } }),
    '/api/nodes/local/meta': (r) => r.fulfill({ status: 503, json: { error: '保存失败' } }),
  })
  await page.getByRole('button', { name: 'web', exact: true }).click()
  const note = page.locator('dialog textarea')
  await note.fill('temporary')
  await page.keyboard.press('Control+k')
  assert.ok(await note.evaluate((el) => el === document.activeElement))
  await page.getByText('保存备注').click()
  await page.getByText('保存失败', { exact: true }).waitFor()
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: '取消' }).click()
  assert.equal(await note.inputValue(), 'temporary')
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: '放弃修改' }).click()
  await page.getByRole('dialog').waitFor({ state: 'hidden' })
})

test('mobile DNS retries failed loads and keeps actions within the viewport', async (t) => {
  const zone = { id: 'demo', name: 'example.org', accountName: 'demo', provider: 'aliyun', recordCount: 1 }
  const record = {
    id: 'web',
    remoteId: 'web',
    name: 'web',
    fqdn: 'web.example.org',
    type: 'A',
    value: '192.0.2.10',
    status: 'ENABLE',
    line: { code: 'default', label: '默认' },
    ttl: 600,
  }
  let failed = true
  const page = await openConsole(
    t,
    'dns',
    {
      '/api/dns/accounts': (r) =>
        r.fulfill({ json: { data: [{ id: 'demo', name: 'demo', provider: 'aliyun' }] } }),
      '/api/dns/zones': (r) =>
        failed ? r.fulfill({ status: 503, json: {} }) : r.fulfill({ json: { data: [zone] } }),
      '/api/dns/zones/demo/records': (r) =>
        r.fulfill({ json: { data: { zone, records: [record], capabilities: {} } } }),
    },
    { width: 320, height: 568 }
  )
  await page.getByText(/域名列表加载失败/).waitFor()
  failed = false
  await page.getByRole('button', { name: '更多操作' }).click()
  await page.getByRole('button', { name: '立即刷新' }).click()
  await page.getByText(zone.name, { exact: true }).click()
  await page.getByText(record.value, { exact: true }).waitFor()
  const edit = await page.locator('main table').getByTitle('编辑').boundingBox()
  assert.ok(edit && edit.x + edit.width <= 320)
  assert.ok(await page.locator('main').evaluate((m) => m.clientWidth === m.scrollWidth))
})

test('back restores a filtered DNS list after a delayed reload', async (t) => {
  const zones = Array.from({ length: 60 }, (_, i) => ({
    id: String(i),
    name: 'site' + i + '.example.org',
    accountName: 'demo',
    provider: 'aliyun',
    recordCount: 0,
  }))
  let delay = false
  const page = await openConsole(t, 'dns', {
    '/api/dns/accounts': (r) => r.fulfill({ json: { data: [{ id: 'demo', name: 'demo' }] } }),
    '/api/dns/zones': async (r) => {
      if (delay) await new Promise((resolve) => setTimeout(resolve, 200))
      await r.fulfill({ json: { data: zones } })
    },
    '/api/dns/zones/59/records': (r) =>
      r.fulfill({ json: { data: { zone: zones[59], records: [], capabilities: {} } } }),
  })
  const search = page.locator('header input:visible')
  await search.fill('demo')
  const last = page.getByRole('button', { name: zones[59].name, exact: true })
  await last.click()
  await page.waitForURL('**/#dns?zone=59')
  assert.equal(await search.inputValue(), '')
  await page.locator('nav').getByText('服务全景').click()
  await page.getByText('暂无服务或项目').waitFor()
  delay = true
  await page.goBack()
  await page.waitForURL('**/#dns?zone=59')
  await page.goBack()
  await last.waitFor()
  assert.equal(await search.inputValue(), 'demo')
  await page.waitForFunction(() => document.querySelector('main').scrollTop > 500)
})

test('original subscription selects one cached source and keeps it when editing', async (t) => {
  const sources = [
    { id: 'old', name: '旧订阅', remote: true, hasOriginal: false },
    { id: 'ready', name: '机场', remote: true, hasOriginal: true },
    { id: 'managed', name: '托管', managed: true, hasOriginal: false },
  ].map((s) => ({ ...s, enabled: true, nodes: [], nodeId: '', fetchNodeId: '' }))
  let device = { id: 'phone', name: '手机', count: 2, sources: [], provider: true }
  const page = await openConsole(t, 'subhub', {
    '/api/subhub': (r) => r.fulfill({ json: { sources, devices: [device], count: 2 } }),
    '/api/subhub/devices/phone': (r) => {
      device = { ...device, ...r.request().postDataJSON() }
      return r.fulfill({ json: { id: device.id } })
    },
  })
  await page.getByRole('button', { name: /^设备订阅/ }).click()
  const edit = page.getByRole('button', { name: '编辑', exact: true })
  await edit.click()
  const dialog = page.getByRole('dialog')
  const format = dialog.getByLabel('订阅格式')
  assert.equal(await format.inputValue(), 'provider')
  await format.selectOption('original')
  assert.equal(await dialog.getByRole('checkbox').count(), 0)
  const source = dialog.getByLabel('订阅来源')
  assert.equal(await source.inputValue(), '')
  assert.ok(await source.locator('option[value="old"]').isDisabled())
  assert.ok(await source.locator('option[value="managed"]').isDisabled())
  await source.selectOption('ready')
  await dialog.getByRole('button', { name: '保存' }).click()
  await page.getByText('手机 · 原样分发').waitFor()
  assert.equal(device.original, true)
  assert.equal(device.provider, false)
  assert.deepEqual(device.sources, ['ready'])
  await edit.click()
  assert.equal(await format.inputValue(), 'original')
  assert.equal(await source.inputValue(), 'ready')
})
