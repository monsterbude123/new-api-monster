# new-api-dev Sub-skill Template — 派生专项 TDD 子 skill

> 当某个具体场景（如"加 channel"、"加计费规则"、"做 i18n 翻译"）成为高频任务，派生本 skill 的子变体，而不是每次都重新走完整 RED→GREEN→REFACTOR 循环。
>
> **核心方法论**：严格 TDD（RED → GREEN → REFACTOR）+ Smoke。详见主 skill `.agents/skills/new-api-dev/SKILL.md`。

## 派生条件

- 同类需求**累计出现 ≥3 次**
- 主 SKILL.md 的某一节可独立成 actionable 流程
- 子变体有自己的"专属踩坑"清单
- 子变体有可重复的 RED-GREEN-REFACTOR 测试模式

## 文件结构

```
new-api-monster/.agents/skills/<sub-skill-name>/
├── SKILL.md              # ≤ 80 行，聚焦本子场景
└── references/
    └── (optional)  # 子场景专属的踩坑 / 模板
```

## SKILL.md 模板

```markdown
---
name: "<sub-skill-name>"
description: "<本子场景做什么 + 何时 invoke>，≤ 200 字符"
---

# <子场景标题>

> **基础铁律继承自**：`.agents/skills/new-api-dev/SKILL.md`（主 skill），以及仓库根 `AGENTS.md` 的 Core Rules。
> 收到本子场景任务时**先 invoke 主 skill**，并显式继承下面三项（缺一项即为残废子 skill）：
>
> 1. `AGENTS.md` Core Rule 7 —— 第一回合用 codegraph 拿符号定位与 blast radius，禁止先 Glob/Grep/Read 探索。
> 2. `AGENTS.md` Core Rule 8 —— 派发子代理时必须嵌入 `.agents/templates/dispatch-gate.yaml` 的 YAML 块。
> 3. 主 skill §2 的 RED → GREEN → REFACTOR 流程；**合法的红灯必须是断言失败**，编译错 / import 错 / `t.Skip()` 都不算。
>
> **核心方法论**：严格 TDD（RED → GREEN → REFACTOR）+ Smoke。

## §1 RED 阶段（本子场景的"先写测试"清单）

> 列 3-5 类 RED 测试，每个对应一个 invariant 或必杀场景。

1. **Test<场景名>_HappyPath** — 正常输入 → 正常输出
2. **Test<场景名>_Boundary** — 边界 / 空 / 0 / nil
3. **Test<场景名>_Bogus** — 非法 / 越界 / 注入
4. **Test<场景名>_Invariant** — 业务不变量
5. **Test<场景名>_ErrorPath** — 错误路径不 panic

## §2 GREEN 阶段（本子场景的"最小实现"指引）

- 改 <某模块> 的 <某函数>
- 复用 <已有 helper>
- 注意 <某个边界>

## §3 REFACTOR 阶段（本子场景的"可优化点"）

- 提取重复到 <某 helper>
- 命名统一为 <某约定>
- 性能瓶颈在 <某处>

## §4 本子场景专属踩坑（继承自主 skill §5 + 新增）

| # | 坑 | 后果 | 正确做法 |
|---|---|---|---|
| 1 | ... | ... | ... |
| 2 | ... | ... | ... |

## §5 子场景的自检清单（≤ 5 项）

- [ ] RED 测试存在，且红灯是**断言失败**（不是编译错 / import 错 / skip）
- [ ] GREEN 后 PASS
- [ ] 包内其他测试仍绿
- [ ] 代码分析变更范围确认（codegraph affected / blast radius 复核）
- [ ] （若本子场景由子代理执行）commit message 由主代理填写，子代理不得 commit
```

> 最后一项写成括号是有意的：按 `AGENTS.md` Core Rule 8，子代理对 git 只读，commit message 只能由主代理写。子 skill 若要求子代理自己 commit，就会和那条红线冲突。

## 已派生的子 skill 示例

- （暂无；按需派生）

## 注意事项

- 子 skill **不是**主 skill 的替代品——它**必须**通过"继承自主 skill"声明让 agent 知道主 skill 存在
- 子 skill 内的"踩坑"应该是主 skill §5 没有的、本场景独有的
- 子 skill 文件大小控制：SKILL.md ≤ 80 行 + references/ 单个文件 ≤ 100 行
- **TDD 优先**：子 skill 即使简化流程，也必须保留 RED → GREEN → REFACTOR 三段。不能省掉 RED。