#!/usr/bin/env node
/**
 * 一次性迁移脚本：将旧版 dnsit 的 SQLite 数据（dnsit.db + master.key）
 * 导入到 HostLens 的 data/dns/ 原子 JSON 存储中。
 *
 * 用法：
 *   node scripts/migrate-dnsit.mjs --from /path/to/dnsit/data --to ./data/dns [--force] [--dry-run]
 *
 * 要求：Node.js 22.5+（内置 node:sqlite，无需安装依赖）
 */
import crypto from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import { DatabaseSync } from 'node:sqlite'

function parseArgs(argv) {
  const args = { from: '', to: './data/dns', force: false, dryRun: false }
  for (let i = 2; i < argv.length; i++) {
    const a = argv[i]
    if (a === '--from' && argv[i + 1]) args.from = argv[++i]
    else if (a === '--to' && argv[i + 1]) args.to = argv[++i]
    else if (a === '--force') args.force = true
    else if (a === '--dry-run') args.dryRun = true
    else if (a === '-h' || a === '--help') {
      console.log('用法: node scripts/migrate-dnsit.mjs --from <dnsit数据目录> --to <hostlens data/dns目录> [--force] [--dry-run]')
      process.exit(0)
    }
  }
  if (!args.from) {
    console.error('错误: 请通过 --from 指定旧版 dnsit 数据目录（包含 dnsit.db 和 master.key）')
    process.exit(1)
  }
  return args
}

function reencryptSecret(keyBuf, acc) {
  // Old dnsit used account.id as AAD; HostLens uses `${account.id}:${account.access_key_id}` as AAD.
  const decipher = crypto.createDecipheriv('aes-256-gcm', keyBuf, Buffer.from(acc.secret_iv, 'base64'))
  decipher.setAAD(Buffer.from(acc.id, 'utf8'))
  decipher.setAuthTag(Buffer.from(acc.secret_tag, 'base64'))
  const plain = Buffer.concat([
    decipher.update(Buffer.from(acc.secret_cipher, 'base64')),
    decipher.final(),
  ]).toString('utf8')
  if (!plain) throw new Error('解密结果为空')

  const iv = crypto.randomBytes(12)
  const cipher = crypto.createCipheriv('aes-256-gcm', keyBuf, iv)
  cipher.setAAD(Buffer.from(`${acc.id}:${acc.access_key_id}`, 'utf8'))
  const enc = Buffer.concat([cipher.update(plain, 'utf8'), cipher.final()])
  return {
    cipher: enc.toString('base64'),
    iv: iv.toString('base64'),
    tag: cipher.getAuthTag().toString('base64'),
    key_version: acc.key_version || 1,
  }
}

function writeJson(filePath, data) {
  fs.writeFileSync(filePath, JSON.stringify(data, null, 2) + '\n', { mode: 0o600 })
}

function main() {
  const opts = parseArgs(process.argv)
  const dbPath = path.join(opts.from, 'dnsit.db')
  const keyPath = path.join(opts.from, 'master.key')

  if (!fs.existsSync(dbPath)) {
    console.error(`错误: 未找到 ${dbPath}`)
    process.exit(1)
  }
  if (!fs.existsSync(keyPath)) {
    console.error(`错误: 未找到 ${keyPath}（缺少 master.key 无法解密云账号 AK/SK）`)
    process.exit(1)
  }

  const keyRaw = fs.readFileSync(keyPath, 'utf8').trim()
  const keyBuf = /^[0-9a-f]{64}$/i.test(keyRaw)
    ? Buffer.from(keyRaw, 'hex')
    : Buffer.from(keyRaw, 'base64')
  if (keyBuf.length !== 32) {
    console.error('错误: master.key 长度不是 32 字节')
    process.exit(1)
  }

  const db = new DatabaseSync(dbPath, { readOnly: true })

  // 1. Accounts
  const rawAccounts = db.prepare('SELECT * FROM accounts').all()
  const accounts = rawAccounts.map((a) => {
    const sealed = reencryptSecret(keyBuf, a)
    return {
      id: a.id,
      provider: a.provider,
      name: a.name,
      access_key_id: a.access_key_id,
      secret: sealed,
      readonly: Boolean(a.is_readonly),
      status: a.status || 'unverified',
      last_verified_at: a.last_verified_at || undefined,
      last_error: a.last_error || undefined,
      created_at: a.created_at,
      updated_at: a.updated_at,
    }
  })

  // 2. Zones
  const rawZones = db.prepare('SELECT * FROM zones').all()
  const zones = rawZones.map((z) => ({
    id: z.id,
    account_id: z.account_id,
    provider: z.provider,
    name: z.name,
    remote_zone_id: z.remote_zone_id || undefined,
    record_count: z.record_count || 0,
    grade_title: z.grade_title || undefined,
    vip_end_at: z.vip_end_at || undefined,
    status: z.status || undefined,
    default_ttl: z.default_ttl || undefined,
    last_synced_at: z.last_synced_at || undefined,
  }))

  // 3. Cached Records
  const rawRecords = db.prepare('SELECT * FROM records').all()
  const recordsByZone = {}
  for (const r of rawRecords) {
    if (!recordsByZone[r.zone_id]) recordsByZone[r.zone_id] = []
    recordsByZone[r.zone_id].push({
      id: r.id,
      zone_id: r.zone_id,
      provider: r.provider,
      remote_record_id: r.remote_record_id,
      name: r.name,
      type: r.type,
      value: r.value,
      ttl: r.ttl,
      line: r.line || undefined,
      line_id: r.line_id || undefined,
      priority: r.priority != null ? r.priority : undefined,
      weight: r.weight != null ? r.weight : undefined,
      status: r.status || 'ENABLE',
      remark: r.remark || undefined,
      remote_updated_at: r.remote_updated_at || undefined,
      synced_at: r.synced_at,
    })
  }

  // 4. Custom Hosts & Addresses
  const rawHosts = db.prepare('SELECT * FROM hosts').all()
  const rawAddrs = db.prepare('SELECT * FROM host_addresses').all()
  const addrsByHost = new Map()
  const hostIdByAddr = new Map()
  for (const a of rawAddrs) {
    hostIdByAddr.set(a.id, a.host_id)
    if (!addrsByHost.has(a.host_id)) addrsByHost.set(a.host_id, [])
    addrsByHost.get(a.host_id).push({
      id: a.id,
      ip: a.ip,
      version: a.version,
      scope: a.scope || 'PUBLIC',
      isPrimary: Boolean(a.is_primary),
      autoCollected: false,
    })
  }
  const customHosts = rawHosts.map((h) => {
    let tags = []
    try {
      tags = JSON.parse(h.tags || '[]')
    } catch {
      tags = []
    }
    return {
      id: h.id,
      name: h.name,
      remark: h.remark || undefined,
      tags,
      status: h.status || 'ACTIVE',
      addresses: addrsByHost.get(h.id) || [],
      createdAt: h.created_at,
      updatedAt: h.updated_at,
    }
  })

  // 5. Record-Host Links
  const rawLinks = db.prepare('SELECT * FROM record_host_links').all()
  const links = rawLinks
    .filter((l) => hostIdByAddr.has(l.host_address_id))
    .map((l) => ({
      id: l.id,
      zoneId: l.zone_id,
      remoteRecordId: l.remote_record_id,
      hostSource: 'custom',
      hostId: hostIdByAddr.get(l.host_address_id),
      hostAddressId: l.host_address_id,
      drift: l.drift || 'NONE',
      createdAt: l.created_at,
      checkedAt: l.checked_at,
    }))

  // 6. Audit Logs
  const rawAudits = db.prepare('SELECT * FROM audit_logs ORDER BY created_at DESC LIMIT 2000').all()
  const audits = rawAudits.map((a) => {
    let before
    let after
    try {
      if (a.before_json) before = JSON.parse(a.before_json)
    } catch {
      before = a.before_json
    }
    try {
      if (a.after_json) after = JSON.parse(a.after_json)
    } catch {
      after = a.after_json
    }
    return {
      id: a.id,
      accountId: a.account_id || undefined,
      zoneId: a.zone_id || undefined,
      zoneName: a.zone_name,
      action: a.action,
      before,
      after,
      result: a.result || 'ok',
      errorCode: a.error_code || undefined,
      errorMessage: a.error_message || undefined,
      requestId: a.request_id || undefined,
      createdAt: a.created_at,
    }
  })

  console.log('已读取旧版 dnsit 数据：')
  console.log(`  - 云账号: ${accounts.length}（全部密钥解密校验通过）`)
  console.log(`  - 域名:   ${zones.length}`)
  console.log(`  - 记录:   ${rawRecords.length}`)
  console.log(`  - 主机:   ${customHosts.length}`)
  console.log(`  - 绑定:   ${links.length}`)
  console.log(`  - 审计:   ${audits.length}`)

  if (opts.dryRun) {
    console.log('[dry-run] 未写入目标目录。')
    return
  }

  const targetAccounts = path.join(opts.to, 'accounts.json')
  if (fs.existsSync(targetAccounts) && !opts.force) {
    console.error(`错误: 目标目录 ${opts.to} 已存在 accounts.json，如需覆盖请加 --force`)
    process.exit(1)
  }

  fs.mkdirSync(opts.to, { recursive: true, mode: 0o700 })
  fs.writeFileSync(path.join(opts.to, 'master.key'), keyBuf.toString('base64'), { mode: 0o600 })
  writeJson(targetAccounts, accounts)
  writeJson(path.join(opts.to, 'zones.json'), zones)
  writeJson(path.join(opts.to, 'records.json'), recordsByZone)
  writeJson(path.join(opts.to, 'hosts.json'), {
    custom_hosts: customHosts,
    node_extra_addresses: {},
  })
  writeJson(path.join(opts.to, 'links.json'), links)
  writeJson(path.join(opts.to, 'audit.json'), audits)

  console.log(`迁移完成！已写入 ${path.resolve(opts.to)}，重启 HostLens Hub 即可生效。`)
}

main()
