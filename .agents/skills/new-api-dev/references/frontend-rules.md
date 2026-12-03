# new-api-dev Frontend — 前端具体写法（含 TDD 测试骨架）

> 本文件是**细节补充文档**，不是规则权威源。
>
> **权威源**：前端规范在 `web/AGENTS.md`；跨端红线（组件复用、Intl locale、受保护标识）在
> `AGENTS.md` Core Rule 10。本文件只补 dev skill 视角的目录结构、常用命令与测试骨架。
> 与权威源冲突时以权威源为准，并删除本文件的冲突内容。
>
> **核心方法论**：严格 TDD（RED → GREEN → REFACTOR）+ Smoke。详见主 SKILL.md §2。

## §1 工程基础

- **包管理**：**强制**用 `bun`（不是 npm/yarn/pnpm）。
  - `bun install` 安装依赖
  - `bun run dev` 启动开发（Rsbuild 默认端口 3000，冲突时自动递增；`make dev-web` 才显式指定 5173）
  - `bun run build` 生产构建（产物在 `web/dist/`）
  - `bun run i18n:sync` i18n 同步（**不会自动补新 key**，仅辅助）
  - `bun run typecheck` tsgo 检查
  - `bun run lint` oxlint 检查
  - **`bun run test` Vitest**（RED/GREEN 阶段使用）
- **前端独立规范**：完整规范在 [web/AGENTS.md](../../../../web/AGENTS.md)，本文件是 dev skill 视角的精简。
- **核心栈**：React 19 + TypeScript + Rsbuild + Base UI + Tailwind CSS。

## §2 目录结构

```
web/src/
├── main.tsx                 # 应用入口
├── App.tsx                   # 路由壳
├── routes/                   # TanStack Router 文件路由
│   ├── __root.tsx
│   ├── _authenticated/       # 需登录的路由组
│   ├── setup/                # 首次安装
│   └── ...
├── features/                 # 业务模块（按域分）
│   ├── dashboard/            # 看板（ModelsFilter / FlowCharts / UserCharts）
│   ├── channels/             # 渠道管理
│   ├── users/                # 用户管理
│   ├── system-settings/      # 系统设置
│   └── ...
├── components/
│   ├── ui/                   # Base UI 组件包装（Combobox / Select / Dialog / Button / Input）
│   ├── layout/               # SectionPageLayout / HeaderLayout
│   ├── datetime-picker.tsx
│   └── dialog.tsx
├── i18n/locales/             # 7 语言 JSON 文件
├── lib/
│   ├── http-client.ts        # axios 实例（baseURL '' + withCredentials）
│   ├── api.ts                # http-client 的门面（re-export）
│   ├── time.ts
│   ├── format.ts
│   └── utils.ts
└── stores/                   # Zustand（auth-store 等）
```

## §3 Dashboard 筛选弹窗标准模板

**改 ModelsFilter 必读**：

- 文件：`web/src/features/dashboard/components/models/models-filter-dialog.tsx`
- 不要新建 dialog 文件——直接改这个
- 5 个字段的**结构**：
  1. 快速时间范围（QuickRange）— 不动
  2. 自定义时间范围（CustomTimeRange）— 不动
  3. 图表设置（TimeGranularity）— 不动
  4. Admin Only 区（isAdmin 才显示）— **新字段都加这里**
  5. Apply / Reset 按钮 — 不动

### 新字段类型速查

| 字段类型 | 组件 | 关键代码 |
|---|---|---|
| 普通文本 | `<Input>` | `<Input value={filters.xxx} onChange={(e) => handleChange('xxx', e.target.value)} />` |
| 选择器 | `<Select>` | 参照 TIME_GRANULARITY_OPTIONS 模式 |
| 日期 | `<DateTimePicker>` | 已封装 |
| Autocomplete | `<Combobox>` | `options: ComboboxInputOption[]` from useQuery |

### Combobox 模板

```tsx
<Combobox
  id="xxx"
  options={xxxOptions}                              // useQuery 拿的列表
  value={filters.xxx ?? ''}
  onValueChange={(value) => handleChange('xxx', value ?? '')}
  placeholder={t('Filter by xxx')}
  searchPlaceholder={t('Filter by xxx')}
  emptyText={t('No matching xxx')}
  allowCustomValue                                  // 用户可手填不在列表里的值
/>
```

数据源写在 `api.ts` 末尾，例：`getTokenKeys({keyword?, limit?})`。

## §4 i18n 强制 7 语言同步

**这是最容易踩雷的地方**——缺一个语言切过去就看到 key 字符串。

| 语言文件 | 文件名 |
|---|---|
| 英文（fallback） | `web/src/i18n/locales/en.json` |
| 简体中文 | `web/src/i18n/locales/zh.json` |
| 繁体中文 | `web/src/i18n/locales/zh-TW.json` |
| 法语 | `web/src/i18n/locales/fr.json` |
| 俄语 | `web/src/i18n/locales/ru.json` |
| 日语 | `web/src/i18n/locales/ja.json` |
| 越南语 | `web/src/i18n/locales/vi.json` |

- 键名 = 英文源字符串（用作 i18next key）
- 模板参数：`{{name}}`、`{{count}}`、`{{user}}` 等
- 调用：`const { t } = useTranslation(); t('Filter by token key')`
- ⚠️ **`bun run i18n:sync` 不会自动添加新键**——必须开发者手动加全 7 个语言。
- 新加字段后 grep 7 个 locale 文件确认新 key 全部存在：`grep -l "新 key" web/src/i18n/locales/*.json`

### 4.1 i18n 的 TDD 模式

i18n key 缺失是真实 bug，**RED 阶段写一个覆盖测试**。

三条硬约束（否则测试永远绿，比没有测试更糟）：

1. **文件位置**：必须落在 `web/src/i18n/__tests__/` 下。`web/vitest.config.ts` 的 `include` 是 `src/**/*.{test,spec}.{ts,tsx}` + `scripts/oxlint/__tests__/*.test.ts`，放在 `web/tests/` 的文件不会被跑。
2. **不要用 `__dirname`**：`web/package.json` 是 `"type": "module"`，ESM 下没有 `__dirname`，用 `import.meta.url`。
3. **locale 文件是嵌套的**：`JSON.parse` 得到的是 `{ translation: {...} }` 这样的对象，`new Set(object)` 会直接抛 `TypeError`。必须先递归扁平成点路径再比对，否则嵌套缺失检测不到。

```ts
// web/src/i18n/__tests__/i18n-coverage.test.ts（Vitest）
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const LOCALES = ['zh', 'zh-TW', 'fr', 'ru', 'ja', 'vi'];
const LOCALES_DIR = join(dirname(fileURLToPath(import.meta.url)), '../locales');

// 递归扁平化 -> { "a.b.c": "value" }
function flatten(obj: Record<string, unknown>, prefix = '', out: Record<string, string> = {}) {
  for (const [k, v] of Object.entries(obj)) {
    const key = prefix ? `${prefix}.${k}` : k;
    if (v && typeof v === 'object' && !Array.isArray(v)) flatten(v as Record<string, unknown>, key, out);
    else out[key] = String(v);
  }
  return out;
}

const readLocale = (l: string) =>
  flatten(JSON.parse(readFileSync(join(LOCALES_DIR, `${l}.json`), 'utf8')));

describe('i18n coverage', () => {
  const enKeys = Object.keys(readLocale('en'));

  for (const locale of LOCALES) {
    it(`${locale} covers all English keys`, () => {
      const other = readLocale(locale);
      const missing = enKeys.filter((k) => !(k in other));
      expect(missing, `Missing keys in ${locale}.json: ${missing.join(', ')}`).toEqual([]);
    });
  }
});
```

RED：故意删一个非英文 key → 测试 FAIL。GREEN：补全 → PASS。REFACTOR：跑全 6 个非 base 语言。

> 注意：`bun run i18n:sync` 会用英文值回填缺失键，跑完 sync 后 `missing` 会变成"英文占位"而不是"缺键"——这个测试防的是漏键，防不了漏翻译。

## §5 类型 + 状态管理

- **TypeScript**：禁止 `any`，优先 `unknown` 或具体类型。
- **组件 props**：**不要**解构，直接 `props.xxx` 访问（避免 re-render 复杂度）。
- **状态**：Zustand + 选择器订阅（不要订阅整个 store）：
  ```ts
  const user = useAuthStore((s) => s.auth.user)  // ✅
  const { user, setUser } = useAuthStore()       // ❌ 整个 store 订阅
  ```
- **数据获取**：React Query（`useQuery` / `useMutation`），统一在 `queryKey` 数组里（层级一致）。
- **错误处理**：服务端错误走 `handleServerError`（统一拦截器），按 HTTP 状态码给提示。

## §6 TDD 前端测试铁律（**新增**）

> **核心原则**：前端组件 / 路由 / hook 改动也必须 RED → GREEN → REFACTOR。

### 6.1 必用的测试类型

| 类型 | 工具 | 用法 |
|---|---|---|
| **组件渲染测试** | Vitest + @testing-library/react | 验证 props 渲染、className 出现 |
| **交互测试** | @testing-library/user-event | click / type / submit 触发回调 |
| **Snapshot** | `expect(container).toMatchSnapshot()` | 仅在稳定组件用，避免被样式微调破坏 |
| **i18n 覆盖** | §4.1 grep 测试 | 7 语言全齐 |
| **Hook 测试** | `renderHook` from testing-library | 自定义 hook 状态机 |
| **Reducer / Store** | 直接调 action + 断言 state | Zustand store |

### 6.2 RED → GREEN → REFACTOR 在前端的具体命令

```bash
cd web

# RED: 写测试 + 跑测试 + 看到 FAIL
bun run test src/features/<area>/__tests__/<x>.test.tsx
# 期望看到 FAIL 摘要

# GREEN: 写最小实现
# <编辑组件文件>
bun run test src/features/<area>/__tests__/<x>.test.tsx

# 改包内其他测试没坏
bun run test src/features/<area>/

# 跨类型 / 类型检查
bun run typecheck
bun run lint

# REFACTOR: 重构 + 每步 bun run test
bun run test src/features/<area>/
```

### 6.3 组件测试骨架

```tsx
// src/features/channels/__tests__/channel-form.test.tsx
import { describe, it, expect, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ChannelForm } from '../components/channel-form';

describe('ChannelForm', () => {
  it('renders empty state', () => {
    render(<ChannelForm onSubmit={vi.fn()} />);
    expect(screen.getByRole('button', { name: /save/i })).toBeInTheDocument();
  });

  it('submits valid form', async () => {
    const onSubmit = vi.fn();
    render(<ChannelForm onSubmit={onSubmit} />);
    await userEvent.type(screen.getByLabelText(/name/i), 'foo');
    await userEvent.click(screen.getByRole('button', { name: /save/i }));
    expect(onSubmit).toHaveBeenCalledWith({ name: 'foo' });
  });

  it('shows error on empty submit', async () => {
    render(<ChannelForm onSubmit={vi.fn()} />);
    await userEvent.click(screen.getByRole('button', { name: /save/i }));
    expect(screen.getByRole('alert')).toHaveTextContent(/required/i);
  });
});
```

### 6.4 RED 阶段"哪些不算"

- ❌ **类型错**当 RED（`Type 'X' is not assignable to ...`）→ 测试代码问题，先修测试
- ❌ **找不到模块**当 RED → import 错，先修测试
- ❌ **`act()` warning** 当 RED → 异步交互未包 act，先修测试

合法 RED：测试**编译通过 + 渲染起来 + 断言失败**。

## §7 复用组件清单

| 用途 | 路径 |
|---|---|
| Dialog / 弹窗 | `web/src/components/dialog.tsx` |
| 删除/危险确认 | `web/src/components/confirm-dialog.tsx` |
| 复制按钮 / 剪贴板 | `web/src/components/copy-button.tsx` + `web/src/hooks/use-copy-to-clipboard.ts` |
| 数据表格（分页/工具栏） | `web/src/components/data-table/`（先读 README.md 与公开导出） |
| 空/加载/错误态 | `web/src/components/empty-state.tsx` / `loading-state.tsx` / `error-state.tsx` |
| 页面布局 | `web/src/components/layout/` |
| Combobox | `web/src/components/ui/combobox.tsx`（含 LegacyComboboxInput） |
| Select | `web/src/components/ui/select.tsx` |
| Input | `web/src/components/ui/input.tsx` |
| Button / Label / Tabs / Table / Tooltip | `web/src/components/ui/` |
| DateTimePicker | `web/src/components/datetime-picker` |
| 多选 | `web/src/components/multi-select.tsx` |
| 图表 | `@visactor/react-vchart` |
| Loading skeleton | `web/src/components/ui/skeleton` |

## §8 性能要点

- `React.memo` / `useMemo` / `useCallback` 只在明确需要时用，不要滥用
- 路由级别 `React.lazy` + `Suspense` 做 code split
- 大列表用 `@tanstack/react-virtual` 虚拟滚动
- 路由切换用 TanStack Router 的 lazy import

## §9 TypeScript + Lint 必跑

```bash
cd web
bun run typecheck    # tsgo -b，0 error 才算通过
bun run lint         # oxlint，改动文件 0 error
bun run test         # Vitest，RED/GREEN 阶段必跑
```

⚠️ **lint 警告**：warning 可接受（项目历史债务），但**当前改动文件**不能新引入 error。

## §10 前端 → 后端联调关键点

- API 实例：axios 实例定义在 `web/src/lib/http-client.ts`；`web/src/lib/api.ts` 是它的门面（re-export）
- 已配置 `baseURL: process.env.VITE_REACT_APP_SERVER_URL || 'http://localhost:3000'`
- 已配置 `withCredentials: true`（带 cookie）
- 已配置 GET 请求去重
- 401/403 在拦截器里统一处理
- 后端 embed 了 web/dist，所以**改前端后必须重建后端 binary**——见 SKILL.md §5 踩坑 #1