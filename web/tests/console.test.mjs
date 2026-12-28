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

test('legacy subscription requires explicit selection and keeps one airport when editing', async (t) => {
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
  await dialog.getByText(/这是旧版订阅/).waitFor()
  assert.ok(await dialog.getByRole('button', { name: '保存' }).isDisabled())
  const format = dialog.getByLabel('订阅配置')
  const source = dialog.getByRole('radio', { name: /机场/ })
  assert.equal(await dialog.getByRole('checkbox').count(), 0)
  await source.check()
  assert.equal(await format.inputValue(), 'original')
  await dialog.getByRole('radio', { name: /旧订阅/ }).check()
  assert.ok(!(await source.isChecked()))
  assert.equal(await format.inputValue(), 'smart')
  assert.equal(await format.locator('option[value="original"]').count(), 0)
  await source.check()
  await dialog.getByRole('button', { name: '保存' }).click()
  await page.getByText('手机 · 原样分发').waitFor()
  assert.equal(device.original, true)
  assert.equal(device.provider, false)
  assert.deepEqual(device.sources, ['ready'])
  await edit.click()
  assert.equal(await format.inputValue(), 'original')
  assert.ok(await source.isChecked())
})

test('mobile rule map preserves order, search and edits without changing the template', async (t) => {
  const info = { id: 'smart', name: '智能分流', builtin: true, revision: 1 }
  const yaml = JSON.stringify({
    'proxy-groups': [
      { name: '节点选择', type: 'select', proxies: ['自动选择'] },
      { name: '自动选择', type: 'url-test' },
    ],
    rules: [
      'DOMAIN,localhost,DIRECT',
      'IP-CIDR,10.0.0.0/8,DIRECT,no-resolve',
      'RULE-SET,openai,节点选择',
      'RULE-SET,github,节点选择',
      'DOMAIN,ads.example,REJECT',
      'GEOIP,CN,DIRECT,no-resolve',
      'MATCH,节点选择',
    ],
  })
  const page = await openConsole(
    t,
    'subhub',
    {
      '/api/subhub': (r) => r.fulfill({ json: { templates: [info], sources: [], devices: [], count: 0 } }),
      '/api/subhub/templates/smart': (r) => r.fulfill({ json: { ...info, yaml } }),
    },
    { width: 390, height: 844 },
  )
  await page.getByRole('button', { name: /^配置模板/ }).click()
  await page.getByRole('button', { name: '分流图' }).click()
  const modal = page.getByRole('dialog')
  const chart = modal.getByRole('region', { name: '分流图' })
  await chart.getByText('本机与局域网').waitFor()
  assert.equal(await chart.getByRole('listitem').count(), 5)
  assert.ok(await modal.evaluate((el) => el.scrollWidth <= el.clientWidth + 1))
  await chart.getByRole('button', { name: /OpenAI/ }).click()
  await chart.getByText('自动选择 · 自动测速').waitFor()
  await chart.getByRole('button', { name: /直连 3/ }).click()
  assert.equal(await chart.getByRole('listitem').count(), 2)
  await chart.getByRole('button', { name: /中国 IP/ }).click()
  await chart.getByText('GEOIP,CN,DIRECT,no-resolve').waitFor()
  await chart.getByRole('button', { name: /全部 7/ }).click()
  await chart.getByRole('searchbox').fill('GitHub')
  assert.equal(await chart.getByRole('listitem').count(), 1)
  await chart.getByText('04 · 1 条规则').waitFor()
  await modal.getByRole('button', { name: '关闭' }).click()
  await page.getByText('查看并复制').click()
  await modal.getByRole('button', { name: '分流规则' }).click()
  await chart.getByText('07 · 兜底 MATCH').waitFor()
  await modal.getByRole('button', { name: '编辑规则' }).click()
  await modal.getByLabel('规则目标').last().selectOption('REJECT')
  await modal.getByRole('button', { name: '分流图', exact: true }).click()
  await chart.getByRole('button', { name: /兜底 MATCH.*拦截/ }).waitFor()
  await modal.getByRole('button', { name: 'YAML', exact: true }).click()
  assert.match(await modal.getByLabel('模板 YAML').inputValue(), /MATCH,REJECT/)
})

test('device rule map loads on request and keeps credentials out of the rendered diagram', async (t) => {
  const device = { id: 'phone', name: '手机', sources: ['a'], original: true }
  const raw = JSON.stringify({
    proxies: [{ password: 'do-not-render', name: 'private-node' }],
    'rule-providers': { news: { url: 'https://test.invalid/secret-path' } },
    'proxy-groups': [{ name: '线路', type: 'select', proxies: ['private-node'] }, null],
    rules: ['RULE-SET,news,线路', 'MATCH,线路'],
  })
  let calls = 0
  const page = await openConsole(t, 'subhub', {
    '/api/subhub': (r) => r.fulfill({ json: { sources: [], devices: [device], count: 0 } }),
    '/api/subhub/preview': (r) => r.fulfill({ json: { body: ++calls === 1 ? raw : 'proxies: [secret]' } }),
  })
  await page.getByRole('button', { name: /^设备订阅/ }).click()
  await page.getByRole('button', { name: '预览配置' }).click()
  const modal = page.getByRole('dialog')
  await modal.waitFor()
  assert.equal(calls, 0)
  await modal.getByRole('button', { name: '分流图' }).click()
  await modal.getByRole('button', { name: /news/ }).click()
  assert.equal(await modal.getByRole('listitem').count(), 2)
  assert.equal(await modal.getByLabel('配置内容').count(), 0)
  assert.doesNotMatch(await modal.textContent(), /do-not-render|secret-path|private-node/)
  await modal.getByText('显示完整内容').click()
  assert.equal(await modal.getByLabel('配置内容').inputValue(), raw)
  assert.equal(calls, 1)
  await modal.getByRole('button', { name: '关闭' }).click()
  await page.getByRole('button', { name: '预览配置' }).click()
  await modal.getByRole('button', { name: '分流图' }).click()
  await modal.getByText(/未找到可展示/).waitFor()
  assert.doesNotMatch(await modal.textContent(), /secret/)
})

test('mobile template editor copies builtins, previews a draft and saves without exposing device secrets', async (t) => {
  const basic = { id: 'basic', name: '基础配置', builtin: true, revision: 1 }
  const templates = [basic]
  const yaml =
    'proxy-groups:\n  - name: 默认\n    type: select\n    x-nodes: all\n    proxies: []\nrules:\n  - MATCH,默认\n'
  let saved
  const page = await openConsole(
    t,
    'subhub',
    {
      '/api/subhub': (r) => r.fulfill({ json: { templates, sources: [], devices: [], count: 0 } }),
      '/api/subhub/templates/basic': (r) => r.fulfill({ json: { ...basic, yaml } }),
      '/api/subhub/templates': (r) => {
        saved = r.request().postDataJSON()
        templates.push({ ...saved, id: 'copy' })
        return r.fulfill({ json: { id: 'copy' } })
      },
      '/api/subhub/preview': (r) => r.fulfill({ json: { body: 'proxies: [secret]' } }),
    },
    { width: 390, height: 844 },
  )
  await page.getByRole('button', { name: /^配置模板/ }).click()
  await page.getByText('查看并复制').click()
  const editor = page.getByRole('dialog', { name: '新建配置模板' })
  await editor.getByLabel('模板名称').fill('手机专用')
  await editor.getByLabel('策略组名称').fill('选择')
  await editor.getByRole('button', { name: 'DNS', exact: true }).click()
  await editor.getByLabel('启用 DNS').check()
  await editor.getByRole('button', { name: 'YAML', exact: true }).click()
  assert.match(await editor.getByLabel('模板 YAML').inputValue(), /MATCH,选择/)
  assert.ok(await editor.evaluate((el) => el.scrollWidth <= el.clientWidth + 1))
  await editor.getByText('预览配置').click()
  const preview = page.getByRole('dialog', { name: '模板预览' })
  await preview.waitFor()
  assert.equal(await preview.getByLabel('配置内容').count(), 0)
  await preview.getByText('显示完整内容').click()
  assert.match(await preview.getByLabel('配置内容').inputValue(), /secret/)
  await preview.getByRole('button', { name: '关闭' }).click()
  await editor.getByText('保存模板').click()
  await page.getByText('手机专用').waitFor()
  assert.match(saved.yaml, /enable: true/)
  assert.doesNotMatch(saved.yaml, /secret/)
})

test('mobile subscription combines personal nodes without carrying over an airport', async (t) => {
  const sources = [
    { id: 'online', name: '上游', remote: true, hasOriginal: true },
    { id: 'imported', name: '导入配置', airport: true, hasOriginal: true },
    { id: 'hk', name: '香港', managed: true },
    { id: 'sg', name: '新加坡', hasOriginal: true },
    { id: 'off', name: '已暂停', enabled: false },
  ].map((s) => ({ enabled: true, nodes: [], ...s }))
  let created
  const page = await openConsole(
    t,
    'subhub',
    {
      '/api/subhub': (r) => r.fulfill({ json: { sources, devices: [], count: 4 } }),
      '/api/subhub/devices': (r) => {
        created = r.request().postDataJSON()
        return r.fulfill({ json: { id: 'd' } })
      },
      '/api/subhub/devices/d/link': (r) => r.fulfill({ json: { path: '/sub/fake' } }),
    },
    { width: 390, height: 844 },
  )
  await page.getByRole('button', { name: '创建设备订阅' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('radio', { name: /上游/ }).check()
  assert.equal(await dialog.getByRole('radio').count(), 2)
  await dialog.getByRole('button', { name: '个人节点' }).click()
  assert.equal(await dialog.getByRole('radio').count(), 0)
  assert.equal(await dialog.getByRole('checkbox').count(), 2)
  const submit = dialog.getByRole('button', { name: '生成订阅链接' })
  assert.ok(await submit.isDisabled())
  await dialog.getByRole('checkbox', { name: /新加坡/ }).check()
  assert.equal(await dialog.getByLabel('订阅配置').inputValue(), 'smart')
  await dialog.getByRole('checkbox', { name: /香港/ }).check()
  assert.equal(await dialog.locator('option[value="original"]').count(), 0)
  assert.ok(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth + 1))
  await submit.click()
  await page.getByRole('dialog', { name: '个人节点 · 订阅链接' }).waitFor()
  assert.deepEqual(created, {
    name: '个人节点',
    sources: ['hk', 'sg'],
    templateId: 'smart',
    paused: false,
    original: false,
    provider: false,
  })
})

test('airport shortcut generates a unique subscription without extra input', async (t) => {
  const sources = ['甲', '乙'].map((name) => ({
    id: name,
    name,
    enabled: true,
    nodes: [],
    remote: true,
    hasOriginal: true,
  }))
  const devices = [{ id: 'old', name: '乙', sources: ['乙'], original: true }]
  let created
  const page = await openConsole(t, 'subhub', {
    '/api/subhub': (r) => r.fulfill({ json: { sources, devices, count: 2 } }),
    '/api/subhub/devices': (r) => {
      created = r.request().postDataJSON()
      return r.fulfill({ json: { id: 'new' } })
    },
    '/api/subhub/devices/new/link': (r) => r.fulfill({ json: { path: '/sub/fake' } }),
  })
  await page.getByRole('button', { name: '创建订阅', exact: true }).last().click()
  await page.getByRole('button', { name: '生成订阅链接' }).click()
  await page.getByRole('dialog', { name: '乙 2 · 订阅链接' }).waitFor()
  assert.deepEqual(created.sources, ['乙'])
  assert.equal(created.name, '乙 2')
  assert.equal(created.original, true)
})

test('Xray displays service traffic and keeps the accounting control opt-in', async (t) => {
  const info = {
    status: 'managed',
    active: 'active',
    version: 'v1',
    task: {},
    supportsTraffic: true,
    settings: { address: 'test.example', port: 443, accounting: true, resetDay: 10, alertGB: 1 },
    traffic: {
      at: Math.floor(Date.now() / 1000),
      today: '2026-12-10',
      days: { '2026-12-10': { in: 100, out: 200 } },
      rate: { in: 10, out: 20 },
      month: 2 * 1024 ** 3,
      previous: 0,
      connections: 2,
    },
  }
  const page = await openConsole(t, 'subhub', {
    '/api/subhub': (r) => r.fulfill({ json: { sources: [], devices: [], count: 0 } }),
    '/api/subhub/xray/local/info': (r) => r.fulfill({ json: info }),
    '/api/subhub/xray/local/suggest': (r) => r.fulfill({ json: info }),
  })
  await page.getByRole('button', { name: /^Xray 服务/ }).click()
  await page.getByText('本周期流量已达到 1 GiB 预警值').waitFor()
  await page.getByText(/已建立 TCP 连接 2/).waitFor()
  await page.getByText('管理配置').click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel(/统计服务流量/).uncheck()
  assert.equal(await dialog.getByLabel('每月重置日').count(), 0)
  await dialog.getByRole('button', { name: '关闭' }).last().click()
})

test('Xray shows installed services and folds both empty and unverified hosts by default', async (t) => {
  const servers = [
    nodes[0],
    nodes[2],
    { ...nodes[1], id: 'denied' },
    { ...nodes[1], id: 'external', capabilities: ['xray_manage_v1'] },
    { ...nodes[1], id: 'managed', capabilities: ['xray_manage_v1'] },
  ]
  const page = await openConsole(t, 'subhub', {
    '/api/nodes': (r) => r.fulfill({ json: { nodes: servers } }),
    '/api/subhub': (r) => r.fulfill({ json: { sources: [], devices: [], count: 0 } }),
    '/api/subhub/xray/local/info': (r) => r.fulfill({ json: { status: 'empty', task: {} } }),
    '/api/subhub/xray/external/info': (r) => r.fulfill({ json: { status: 'external', task: {} } }),
    '/api/subhub/xray/managed/info': (r) =>
      r.fulfill({ json: { status: 'managed', active: 'inactive', task: {}, settings: {} } }),
  })
  await page.getByRole('button', { name: /^Xray 服务/ }).click()
  const summary = page.locator('summary').filter({ hasText: '其他服务器' })
  await summary.waitFor()
  await page.getByText('管理配置', { exact: true }).waitFor()
  await page.locator('#xray-external').getByText('外部安装', { exact: true }).waitFor()
  const visible = () =>
    page.locator('section[id^="xray-"]:visible').evaluateAll((els) => els.map((el) => el.id))
  const expected = ['xray-external', 'xray-managed']
  assert.match(await summary.innerText(), /未部署 1 台/)
  assert.match(await summary.innerText(), /状态未确认 2 台/)
  assert.deepEqual(await visible(), expected)
  await summary.click()
  assert.deepEqual(await visible(), [...expected, 'xray-local', 'xray-offline', 'xray-denied'])
  await summary.click()
  await page.getByLabel('按 Xray 状态筛选').selectOption('未部署')
  assert.deepEqual(await visible(), ['xray-local'])
  await page.getByLabel('按 Xray 状态筛选').selectOption('')
  await page.locator('header input:visible').fill('上海')
  await page.getByText('一键部署 Xray', { exact: true }).waitFor()
  assert.deepEqual(await visible(), ['xray-local'])
})

test('Xray folds unverified hosts even when no Agent reports an empty installation', async (t) => {
  const servers = [
    nodes[1],
    nodes[2],
    { ...nodes[1], id: 'third' },
    { ...nodes[1], id: 'running', capabilities: ['xray_manage_v1'] },
  ]
  const page = await openConsole(t, 'subhub', {
    '/api/nodes': (r) => r.fulfill({ json: { nodes: servers } }),
    '/api/subhub': (r) => r.fulfill({ json: { sources: [], devices: [], count: 0 } }),
    '/api/subhub/xray/running/info': (r) =>
      r.fulfill({ json: { status: 'managed', active: 'active', task: {}, settings: {} } }),
  })
  await page.getByRole('button', { name: /^Xray 服务/ }).click()
  await page.getByText('管理配置', { exact: true }).waitFor()
  const visible = page.locator('section[id^="xray-"]:visible')
  assert.equal(await visible.count(), 1)
  const summary = page.locator('summary').filter({ hasText: '其他服务器' })
  assert.match(await summary.innerText(), /状态未确认 3 台/)
  await summary.click()
  assert.equal(await visible.count(), 4)
  await page.getByRole('button', { name: /^设备订阅/ }).click()
  await page.getByRole('button', { name: /^Xray 服务/ }).click()
  await page.getByText('管理配置', { exact: true }).waitFor()
  assert.equal(await visible.count(), 1)
})
