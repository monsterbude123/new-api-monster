#!/usr/bin/env node
/**
 * Apply a deployment branding profile to a new-api checkout.
 *
 * The transformer is deterministic and idempotent: running it twice against the
 * same checkout produces the same tree, and a second run reports "unchanged"
 * instead of failing. Every edit anchors on a value-agnostic pattern, so an
 * upstream refactor that moves a constant is reported as a hard error rather
 * than silently skipped.
 *
 * Usage:
 *   node apply-branding.mjs --target <checkout> --profile <profile.json> [options]
 *
 * Options:
 *   --target <dir>     Checkout to modify (default: current directory)
 *   --profile <file>   Branding profile JSON (required)
 *   --offline          Do not download the logo; fail if it is missing locally
 *   --dry-run          Report the planned edits without writing anything
 *   --best-effort      Warn instead of failing when an anchor is missing
 *   --quiet            Only print the summary
 */
import { createHash } from 'node:crypto'
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'

const args = parseArgs(process.argv.slice(2))

if (!args.profile) {
  fail('missing required --profile <file>')
}

const profilePath = resolve(toNative(args.profile))
if (!existsSync(profilePath)) {
  fail(`profile not found: ${profilePath}`)
}
const profile = JSON.parse(readFileSync(profilePath, 'utf8'))

const target = resolve(toNative(args.target ?? process.cwd()))
if (!existsSync(join(target, 'web', 'src', 'styles', 'theme.css'))) {
  fail(`target does not look like a new-api checkout: ${target}`)
}

const product = profile.product ?? {}
const name = product.name ?? profile.displayName
const description = product.description ?? name
const logo = product.logo ?? {}
const logoFileName = logo.fileName ?? 'logo.jpg'
const logoPublicPath = logo.publicPath ?? `/${logoFileName}`
const logoTarget = join(target, 'web', 'public', logoFileName)

const lightTokens = profile.theme?.light ?? {}
const darkTokens = profile.theme?.dark ?? {}

// Currency display: the deployment decides how money is shown (symbol,
// display type, USD→local rate). Omit the block to keep upstream defaults.
const currency = profile.currency ?? {}
const currencyEdits = []

if (currency.displayType) {
  const goConstant = {
    USD: 'QuotaDisplayTypeUSD',
    CNY: 'QuotaDisplayTypeCNY',
    TOKENS: 'QuotaDisplayTypeTokens',
    CUSTOM: 'QuotaDisplayTypeCustom',
  }[String(currency.displayType).toUpperCase()]
  if (!goConstant) {
    fail(`currency.displayType 不支持: ${currency.displayType}`)
  }
  currencyEdits.push(
    {
      file: 'setting/operation_setting/general_setting.go',
      label: 'backend quota display type',
      pattern: /(\tQuotaDisplayType:\s+)QuotaDisplayType\w+,/,
      replacement: (match, prefix) => `${prefix}${goConstant},`,
    },
    {
      file: 'web/src/stores/system-config-store.ts',
      label: 'frontend default quota display type',
      pattern: /(quotaDisplayType:\s*')(USD|CNY|TOKENS|CUSTOM)(',)/,
      replacement: (match, prefix, _old, suffix) =>
        `${prefix}${String(currency.displayType).toUpperCase()}${suffix}`,
    },
  )
}

// symbol 留空（或 hideSymbol=true）= 合规模式：金额保留、货币符号全部剥离。
// 仅在显式声明时生效（symbol 字段存在且为空），不影响只改 displayType 的 profile。
// 所有匹配模式同时兼容「上游原始态」与「已应用态」，保证脚本幂等可重跑。
const hideSymbol =
  currency.hideSymbol === true ||
  (currency.symbol !== undefined && currency.symbol === '')

if (hideSymbol || currency.symbol) {
  const jsSymbol = escapeJsString(currency.symbol ?? '')
  const goSymbol = escapeGoString(currency.symbol ?? '')
  currencyEdits.push(
    {
      file: 'setting/operation_setting/general_setting.go',
      label: hideSymbol ? 'backend CNY symbol (hidden)' : 'backend CNY symbol',
      // 原始态 return "¥"；已应用态 return ""（或自定义符号）
      pattern: /(case QuotaDisplayTypeCNY:\s*\n\s*return )"[^"]*"/,
      replacement: (match, prefix) => `${prefix}"${goSymbol}"`,
    },
    {
      file: 'web/src/lib/currency.ts',
      label: 'frontend CNY meta symbol',
      // 原始态 symbol: '¥'；已应用态 symbol: ''（或自定义符号）
      pattern: /symbol: '(?:¥)?',/,
      replacement: () => `symbol: '${jsSymbol}',`,
    },
    {
      file: 'web/src/stores/system-config-store.ts',
      label: 'frontend custom currency symbol',
      pattern: /(customCurrencySymbol:\s*')[^']*(')/,
      replacement: (match, prefix, suffix) => `${prefix}${jsSymbol}${suffix}`,
    },
    hideSymbol
      ? {
          // 合规模式：Intl 的 narrowSymbol "¥"(U+00A5) 与全角 "￥"(U+FFE5) 一律剥离
          file: 'web/src/lib/currency.ts',
          label: 'frontend currency symbols stripped from formatted output',
          pattern:
            /\n([ \t]*)(?:return formatted|return meta\.currencyCode === 'CNY'\s*\n[ \t]*\? formatted\.replace\([^)]*\)\s*\n[ \t]*: formatted)/,
          replacement: (match, indent) =>
            `\n${indent}return meta.currencyCode === 'CNY'\n` +
            `${indent}  ? formatted.replace(/[\\u00A5\\uFFE5]/g, '')\n` +
            `${indent}  : formatted`,
        }
      : {
          // Intl renders the narrow symbol "¥" (U+00A5); Chinese typography
          // expects the full-width "￥" (U+FFE5).
          file: 'web/src/lib/currency.ts',
          label: 'frontend CNY full-width symbol in formatted output',
          pattern:
            /\n([ \t]*)(?:return formatted|return meta\.currencyCode === 'CNY'\s*\n[ \t]*\? formatted\.replace\([^)]*\)\s*\n[ \t]*: formatted)/,
          replacement: (match, indent) =>
            `\n${indent}return meta.currencyCode === 'CNY'\n` +
            `${indent}  ? formatted.replace(/\\u00A5/g, '${jsSymbol}')\n` +
            `${indent}  : formatted`,
        },
    {
      file: 'setting/operation_setting/general_setting.go',
      label: 'backend custom currency symbol',
      pattern: /(CustomCurrencySymbol:\s+)"[^"]*",/,
      replacement: (match, prefix) => `${prefix}"${goSymbol}",`,
    },
  )
}

if (currency.usdExchangeRate) {
  const rate = Number(currency.usdExchangeRate)
  if (!Number.isFinite(rate) || rate <= 0) {
    fail(`currency.usdExchangeRate 必须是正数: ${currency.usdExchangeRate}`)
  }
  currencyEdits.push(
    {
      file: 'setting/operation_setting/payment_setting_old.go',
      label: 'backend USD exchange rate',
      pattern: /var USDExchangeRate = [\d.]+/,
      replacement: () => `var USDExchangeRate = ${rate}`,
    },
    {
      file: 'web/src/stores/system-config-store.ts',
      label: 'frontend USD exchange rate',
      pattern: /(usdExchangeRate:\s*)[\d.]+/,
      replacement: (match, prefix) => `${prefix}${rate}`,
    },
    {
      file: 'web/src/stores/system-config-store.ts',
      label: 'frontend custom currency exchange rate',
      pattern: /(customCurrencyExchangeRate:\s*)[\d.]+/,
      replacement: (match, prefix) => `${prefix}${rate}`,
    },
  )
}

const log = (message) => {
  if (!args.quiet) console.log(message)
}

/* ── text edits ───────────────────────────────────────────────────────── */

const edits = [
  {
    file: 'web/src/lib/constants.ts',
    label: 'frontend default system name',
    pattern: /export const DEFAULT_SYSTEM_NAME = '[^']*'/,
    replacement: () => `export const DEFAULT_SYSTEM_NAME = '${name}'`,
  },
  {
    file: 'web/src/lib/constants.ts',
    label: 'frontend default logo',
    pattern: /export const DEFAULT_LOGO = '[^']*'/,
    replacement: () => `export const DEFAULT_LOGO = '${logoPublicPath}'`,
  },
  {
    file: 'web/src/components/layout/components/footer.tsx',
    label: 'footer product name',
    pattern: /(const displayName = systemName \|\| props\.name \|\| )'[^']*'/,
    replacement: (match, prefix) => `${prefix}'${name}'`,
  },
  {
    file: 'web/src/components/layout/components/footer.tsx',
    label: 'footer logo fallback',
    pattern: /(const displayLogo = systemLogo \|\| props\.logo \|\| )'[^']*'/,
    replacement: (match, prefix) => `${prefix}'${logoPublicPath}'`,
  },
  {
    file: 'web/src/components/layout/components/system-brand.tsx',
    label: 'sidebar product name',
    pattern: /(const name = status\?\.system_name \|\| props\.defaultName \|\| )'[^']*'/,
    replacement: (match, prefix) => `${prefix}'${name}'`,
  },
  {
    file: 'web/src/assets/logo.tsx',
    label: 'inline logo title',
    pattern: /<title>[^<]*<\/title>/,
    replacement: () => `<title>${name}</title>`,
  },
  {
    file: 'web/index.html',
    label: 'document title',
    pattern: /<title>[^<]*<\/title>/,
    replacement: () => `<title>${name}</title>`,
  },
  {
    file: 'web/index.html',
    label: 'document meta title',
    pattern: /(<meta\s+name="title"\s+content=")[^"]*(")/,
    replacement: (match, prefix, suffix) => `${prefix}${name}${suffix}`,
  },
  {
    file: 'web/index.html',
    label: 'document meta description',
    pattern: /(<meta\s+name="description"\s+content=")[^"]*(")/,
    replacement: (match, prefix, suffix) => `${prefix}${description}${suffix}`,
  },
  {
    file: 'web/rsbuild.config.ts',
    label: 'bundled favicon',
    pattern: /favicon: '[^']*'/,
    replacement: () => `favicon: './public/${logoFileName}'`,
  },
  {
    file: 'common/constants.go',
    label: 'backend default system name',
    pattern: /(var SystemName = )"[^"]*"/,
    replacement: (match, prefix) => `${prefix}"${name}"`,
  },
  {
    file: 'common/constants.go',
    label: 'backend default logo',
    pattern: /(var Logo = )"[^"]*"/,
    replacement: (match, prefix) => `${prefix}"${logoPublicPath}"`,
  },
]

// Currency edits are appended last so the text-edit list stays readable.
edits.push(...currencyEdits)

// Glassmorphism layer: idempotent marker-delimited block appended to theme.css.
const GLASS_BEGIN =
  '/* ===== deployment-style: glassmorphism (generated; do not edit) ===== */'
const GLASS_END = '/* ===== end deployment-style ===== */'

function glassCss() {
  return `${GLASS_BEGIN}
/* 全局拟态玻璃：body 柔和品牌渐变打底；卡片/侧栏/浮层半透明 + 背景模糊。
   全部走 CSS 变量，深浅主题自动适配。强度如需调整改这里的百分比与 blur 值。 */
:root {
  --glass-blur: blur(16px) saturate(150%);
  --glass-blur-strong: blur(18px) saturate(150%);
}

body {
  background-attachment: fixed;
  background-image:
    radial-gradient(1100px 700px at 0% -8%,
      color-mix(in oklch, var(--primary) 14%, transparent), transparent 62%),
    radial-gradient(900px 620px at 100% 8%,
      color-mix(in oklch, var(--chart-2, var(--primary)) 10%, transparent), transparent 58%),
    radial-gradient(1000px 800px at 46% 112%,
      color-mix(in oklch, var(--primary) 9%, transparent), transparent 60%);
}

.bg-card,
.bg-sidebar,
[data-slot='card'] {
  background-color: color-mix(in oklch, var(--card) 74%, transparent);
  -webkit-backdrop-filter: var(--glass-blur);
  backdrop-filter: var(--glass-blur);
  border-color: color-mix(in oklch, var(--border) 60%, transparent);
  box-shadow: 0 10px 36px color-mix(in oklch, black 7%, transparent);
}

.dark .bg-card,
.dark .bg-sidebar,
.dark [data-slot='card'] {
  background-color: color-mix(in oklch, var(--card) 64%, transparent);
  box-shadow: 0 12px 40px color-mix(in oklch, black 28%, transparent);
}

.bg-popover,
[data-slot='dialog-content'],
[data-slot='sheet-content'],
[data-slot='dropdown-menu-content'] {
  background-color: color-mix(in oklch, var(--popover) 78%, transparent);
  -webkit-backdrop-filter: var(--glass-blur-strong);
  backdrop-filter: var(--glass-blur-strong);
}
${GLASS_END}
`
}

function applyGlassLayer() {
  const relative = 'web/src/styles/theme.css'
  const absolute = join(target, relative)
  const label = `${relative} — glassmorphism layer`
  if (!existsSync(absolute)) {
    failed = true
    console.error(`  ✗ ${label}: missing-file`)
    return { label, status: 'missing-file' }
  }
  const before = readFileSync(absolute, 'utf8')
  const blockPattern = new RegExp(
    `${GLASS_BEGIN.replace(/[*/]/g, '\\$&')}[\\s\\S]*?${GLASS_END.replace(/[*/]/g, '\\$&')}\\n?`,
  )
  const without = before.replace(blockPattern, '')
  const after = without + (without.endsWith('\n') ? '' : '\n') + glassCss()
  if (after === before) {
    log(`  · ${label} [unchanged]`)
    return { label, status: 'unchanged' }
  }
  if (!args.dryRun) writeFileSync(absolute, after, 'utf8')
  log(`  → ${label} [${args.dryRun ? 'planned' : 'changed'}]`)
  return { label, status: args.dryRun ? 'planned' : 'changed' }
}

/* ── run ───────────────────────────────────────────────────────────────── */

const results = []
let failed = false

for (const edit of edits) {
  const absolute = join(target, edit.file)
  if (!existsSync(absolute)) {
    report(edit, 'missing-file')
    continue
  }
  const before = readFileSync(absolute, 'utf8')
  const match = before.match(edit.pattern)
  if (!match) {
    report(edit, 'anchor-missing')
    continue
  }
  const after = before.replace(edit.pattern, edit.replacement)
  if (after === before) {
    report(edit, 'unchanged')
    continue
  }
  if (!args.dryRun) writeFileSync(absolute, after, 'utf8')
  report(edit, args.dryRun ? 'planned' : 'changed')
}

// Theme tokens.
const themeResult = applyThemeTokens()
results.push(themeResult)

// Optional global glassmorphism layer (profile style.glass).
if (profile.style?.glass) {
  results.push(applyGlassLayer())
}

// Logo asset.
const logoResult = await placeLogo()
results.push(logoResult)

/* ── report ────────────────────────────────────────────────────────────── */

const counts = results.reduce((acc, item) => {
  acc[item.status] = (acc[item.status] ?? 0) + 1
  return acc
}, {})

log('')
log(`branding profile : ${profile.id ?? profilePath}`)
log(`target           : ${target}`)
log(`product name     : ${name}`)
log(`logo             : ${logoPublicPath} (${logo.sourceUrl ?? 'local'})`)
log(
  `theme tokens     : ${Object.keys(lightTokens).length} light / ${Object.keys(darkTokens).length} dark`,
)
log(
  `summary          : ${Object.entries(counts)
    .map(([status, count]) => `${status}=${count}`)
    .join(' ')}`,
)

if (failed) {
  process.exitCode = 1
}

function report(edit, status) {
  results.push({ label: `${edit.file} — ${edit.label}`, status })
  if (status === 'anchor-missing' || status === 'missing-file') {
    failed = true
    console.error(
      `  ✗ ${edit.file} — ${edit.label}: ${status}. The upstream anchor moved; update the profile transformer before shipping.`,
    )
    return
  }
  log(`  ${status === 'changed' || status === 'planned' ? '→' : '·'} ${edit.file} — ${edit.label} [${status}]`)
}

function applyThemeTokens() {
  const relative = 'web/src/styles/theme.css'
  const absolute = join(target, relative)
  const label = `${relative} — theme tokens`
  if (!existsSync(absolute)) {
    failed = true
    console.error(`  ✗ ${label}: missing-file`)
    return { label, status: 'missing-file' }
  }
  const before = readFileSync(absolute, 'utf8')
  let after = before
  const missing = []

  for (const [selector, tokens] of [
    [':root', lightTokens],
    ['.dark', darkTokens],
  ]) {
    if (Object.keys(tokens).length === 0) continue
    const block = findBlock(after, selector)
    if (!block) {
      failed = true
      console.error(`  ✗ ${label}: block "${selector}" not found`)
      return { label, status: 'anchor-missing' }
    }
    const body = after.slice(block.bodyStart, block.bodyEnd)
    const nextBody = replaceTokens(body, tokens, missing)
    after = after.slice(0, block.bodyStart) + nextBody + after.slice(block.bodyEnd)
  }

  if (missing.length > 0) {
    console.error(`  ! ${label}: tokens not present in upstream stylesheet: ${missing.join(', ')}`)
    if (!args.bestEffort) {
      failed = true
      return { label, status: 'anchor-missing' }
    }
  }

  if (after === before) {
    log(`  · ${label} [unchanged]`)
    return { label, status: 'unchanged' }
  }
  if (!args.dryRun) writeFileSync(absolute, after, 'utf8')
  log(`  → ${label} [${args.dryRun ? 'planned' : 'changed'}]`)
  return { label, status: args.dryRun ? 'planned' : 'changed' }
}

async function placeLogo() {
  const label = `web/public/${logoFileName} — logo asset`
  if (args.offline) {
    if (!existsSync(logoTarget)) {
      failed = true
      console.error(`  ✗ ${label}: offline mode and the asset is missing`)
      return { label, status: 'missing-file' }
    }
    log(`  · ${label} [kept, offline]`)
    return { label, status: 'unchanged' }
  }
  if (!logo.sourceUrl) {
    console.error(`  ! ${label}: profile has no logo.sourceUrl, keeping the upstream asset`)
    return { label, status: 'unchanged' }
  }
  let bytes
  try {
    const response = await fetch(logo.sourceUrl)
    if (!response.ok) {
      throw new Error(`HTTP ${response.status}`)
    }
    bytes = Buffer.from(await response.arrayBuffer())
  } catch (error) {
    failed = true
    console.error(`  ✗ ${label}: download failed — ${error.message}`)
    return { label, status: 'download-failed' }
  }
  const digest = createHash('sha256').update(bytes).digest('hex').slice(0, 12)
  const existing = existsSync(logoTarget)
    ? createHash('sha256')
        .update(readFileSync(logoTarget))
        .digest('hex')
        .slice(0, 12)
    : null
  if (existing === digest) {
    log(`  · ${label} [unchanged, ${bytes.length} bytes, sha256:${digest}]`)
    return { label, status: 'unchanged' }
  }
  if (!args.dryRun) {
    mkdirSync(dirname(logoTarget), { recursive: true })
    writeFileSync(logoTarget, bytes)
  }
  log(`  → ${label} [${args.dryRun ? 'planned' : 'changed'}, ${bytes.length} bytes, sha256:${digest}]`)
  return { label, status: args.dryRun ? 'planned' : 'changed' }
}

/* ── helpers ───────────────────────────────────────────────────────────── */

/**
 * Locate a top-level CSS block by selector and return the body range.
 * Only flat blocks are supported, which is what theme.css uses.
 */
function findBlock(css, selector) {
  const pattern = new RegExp(`(^|[\\s,}])${escapeRegExp(selector)}\\s*\\{`, 'm')
  const match = pattern.exec(css)
  if (!match) return null
  const openIndex = css.indexOf('{', match.index)
  let depth = 0
  for (let index = openIndex; index < css.length; index += 1) {
    const char = css[index]
    if (char === '{') depth += 1
    else if (char === '}') {
      depth -= 1
      if (depth === 0) {
        return { bodyStart: openIndex + 1, bodyEnd: index }
      }
    }
  }
  return null
}

function replaceTokens(body, tokens, missing) {
  let next = body
  for (const [token, value] of Object.entries(tokens)) {
    const pattern = new RegExp(`^([ \\t]*)${escapeRegExp(token)}[ \\t]*:[^;]*;`, 'm')
    if (!pattern.test(next)) {
      missing.push(token)
      continue
    }
    next = next.replace(pattern, (_match, indent) => `${indent}${token}: ${value};`)
  }
  return next
}

function escapeRegExp(value) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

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
  console.error(`apply-branding: ${message}`)
  process.exit(2)
}

/** Git Bash hands out MSYS-style paths ("/c/Users/…") that Node cannot resolve. */
function toNative(value) {
  if (/^\/[a-zA-Z]\//.test(value)) {
    return `${value[1].toUpperCase()}:${value.slice(2)}`
  }
  return value
}

/** Escape a symbol for embedding in a single-quoted JS/TS string literal. */
function escapeJsString(value) {
  return String(value).replace(/\\/g, '\\\\').replace(/'/g, "\\'")
}

/** Escape a symbol for embedding in a double-quoted Go string literal. */
function escapeGoString(value) {
  return String(value).replace(/\\/g, '\\\\').replace(/"/g, '\\"')
}
