#!/usr/bin/env node
/**
 * Render the compose `.env` for a deployment variant from its branding profile.
 *
 * A deployment variant is fully described by one profile file: product name,
 * logo, theme tokens and where it lives on the target host. This script turns
 * the `deployment` block into the `.env` that `templates/docker-compose.school.yml`
 * consumes.
 *
 * Usage:
 *   node render-deploy-env.mjs --profile <profile.json> --out <path/to/.env>
 *                              [--session-secret <value>] [--keep-secret]
 *
 * --keep-secret   reuse the SESSION_SECRET already present in the output file
 *                 (so re-rendering for a name/logo change does not invalidate
 *                 every user session).
 */
import { randomBytes } from 'node:crypto'
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'

const args = parseArgs(process.argv.slice(2))

if (!args.profile) fail('missing required --profile <file>')
if (!args.out) fail('missing required --out <path>')

const profilePath = resolve(toNative(args.profile))
if (!existsSync(profilePath)) fail(`profile not found: ${profilePath}`)
const profile = JSON.parse(readFileSync(profilePath, 'utf8'))

const deployment = profile.deployment ?? {}
const outPath = resolve(toNative(args.out))

const existing = existsSync(outPath) ? readFileSync(outPath, 'utf8') : ''
const existingSecret = existing.match(/^SESSION_SECRET=(.*)$/m)?.[1]?.trim()

let secret = args.sessionSecret
if (!secret && args.keepSecret) secret = existingSecret
if (!secret) secret = randomBytes(24).toString('hex')

const values = {
  SESSION_SECRET: secret,
  HOST_PORT: String(deployment.hostPort ?? 3100),
  IMAGE: `${deployment.imageName ?? `new-api-${profile.id}`}:latest`,
  CONTAINER_NAME: deployment.containerName ?? `new-api-${profile.id}`,
  TZ: deployment.timezone ?? 'Asia/Shanghai',
  GIN_MODE: 'release',
}

const body = [
  '# 部署环境变量（由 render-deploy-env.mjs 从 profile 生成，勿提交）',
  ...Object.entries(values).map(([key, value]) => `${key}=${value}`),
  '',
].join('\n')

if (!args.dryRun) writeFileSync(outPath, body, 'utf8')

console.log(`profile   : ${profile.id}`)
console.log(`product   : ${profile.product?.name ?? profile.displayName}`)
console.log(`image     : ${values.IMAGE}`)
console.log(`container : ${values.CONTAINER_NAME}`)
console.log(`host port : ${values.HOST_PORT}`)
console.log(`remote dir: ${deployment.remoteDir ?? '(未指定)'}`)
console.log(
  `secret    : ${args.sessionSecret || args.keepSecret ? '沿用传入值' : '新生成（随机）'}`,
)
console.log(`written   : ${outPath}${args.dryRun ? ' [dry-run]' : ''}`)

function parseArgs(argv) {
  const parsed = {}
  for (let index = 0; index < argv.length; index += 1) {
    const arg = argv[index]
    if (!arg.startsWith('--')) continue
    const rawKey = arg.slice(2)
    const key = rawKey.replace(/-([a-z])/g, (_match, letter) =>
      letter.toUpperCase(),
    )
    if (rawKey.startsWith('no-')) {
      parsed[key] = false
      continue
    }
    const next = argv[index + 1]
    if (next === undefined || next.startsWith('--')) {
      parsed[key] = true
      continue
    }
    parsed[key] = next
    index += 1
  }
  return parsed
}

function fail(message) {
  console.error(`render-deploy-env: ${message}`)
  process.exit(2)
}

/** Git Bash hands out MSYS-style paths ("/c/Users/…") that Node cannot resolve. */
function toNative(value) {
  if (/^\/[a-zA-Z]\//.test(value)) {
    return `${value[1].toUpperCase()}:${value.slice(2)}`
  }
  return value
}
