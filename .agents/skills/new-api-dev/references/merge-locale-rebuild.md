# locale（web/src/i18n/locales/*.json）合并与修复口径

SSOT 说明：本文件持有「locale 合并冲突/污染怎么修」的可复用口径；
`scripts/sync-i18n.mjs` 是日常同步工具（值不变，只做 key 集合/排序规整）。
本页反例全部来自 2026-12-07 合并实测。

## 背景：自动合并为什么会产生问题

locale 文件的 leaf key 层是 flat JSON、key=英文原句，包在根级 `translation` 命名空间下。合并时 git 逐行自动合并：
两侧各自新增同一个 key 会造成**同 key 出现两次**（位置不同、值可能不同）；
两侧相邻行改动则各自并入。`JSON.parse` 对重复 key 取**最后一次出现**——
这就是「sync 之后某些 key 的值变了」的机制：sync 脚本 parse 后重写，
重复 key 中排后面的值胜出。fork 与 upstream 对同一 key 各有翻译时，
胜者由**文件里的行序**决定，不由合并意图决定。

## 铁律

1. **MUST 确定性重建**：locale 出现污染/可疑值时，用 `git merge-file -p ours base theirs`
   从三个 git 对象重新生成自动合并结果（ours=HEAD 版、base=merge-base 版、theirs=upstream 版），
   禁止把中间 dump 文件当恢复源。2026-12-07 反例：restore 脚本用过期 dump，
   把 fork 未动过的 key 覆盖成 fork 旧值，7 个 locale 返工多轮。
2. **MUST 分歧判定基准 = merge-base**：
   - `fork[k] !== undefined && (base[k] === undefined || base[k] !== fork[k])`
     ⇒ fork 刻意新增/改过该 key ⇒ **fork 值胜**（fork 的并发看板、ASR 术语等）。
   - fork 值 ≡ base 值 ⇒ fork 没动过 ⇒ **merged/upstream 值胜**（upstream 的术语改进，
     如缓存计费 key 由「12 小时缓存写入价格」改进为「缓存写入单价（12 小时）」）。
   - 拿 fork 直接比 upstream 判分歧是错的：会把第二种情况误判成 fork 分歧。
3. **MUST 修完跑 在 web/ 目录下执行 `node scripts/sync-i18n.mjs` 两次（脚本按 cwd 解析 locales 目录，必须在 web/ 包根跑）**：第二次零 diff = 幂等成立；
   同时抽验 fork 关键 key（并发看板、ASR）与 upstream 改进 key 的值各在预期。
4. **MUST fork 独有 key 全量存活核对**：`fork 有而 upstream 无`的 key 逐个在最终文件中
   且值等于 fork（2026-12-07 实测 fork 独有 ≈128 key/语言，含并发控制线 7 语言翻译）。
5. **NEVER 用 sync 报告里的 untranslated/extras 直接当错误修**：extras 是「base 之外
   的多余 key」被搬去 `_extras/`，untranslated 只是疑似未翻译清单——都不是数据损坏。

## 确定性重建剧本（可复制）

```bash
BASE=$(git merge-base HEAD origin-main)
for lang in en zh zh-TW fr ru ja vi; do
  git show HEAD:web/src/i18n/locales/$lang.json        > tmp-ours.json
  git show $BASE:web/src/i18n/locales/$lang.json       > tmp-base.json
  git show origin-main:web/src/i18n/locales/$lang.json > tmp-theirs.json
  git merge-file -p --marker-size=7 tmp-ours.json tmp-base.json tmp-theirs.json > tmp-merged.json
done
```
产物应零冲突标记（locale 通常无真冲突；有标记 = 两侧同区大改，回 git-conflict-craft 流程）。
merge-file 的 tmp 文件只是它自己的输入输出（git 要求落盘路径）；**禁止的是把 dump 当「恢复源」或跨进程传递数据载体**——应用分歧规则时，node 直接 `execSync('git show <ref>:...')` 读 git 对象，不读任何落盘 dump（路径错位反例见 repo-env-quirks.md）。

## 已知坑

- `bun install --force` 与 locale 无关但会触发 IDE 文件监视；观测到「写入后几秒内文件
  回滚成旧内容」时先怀疑开着的 IDE 缓冲回写，处置：写完立即 `git add` 冻结进 index 再验。
- sync 脚本按「leaf key 最多的 locale」自动选 base；合并后若某 locale 行数异常膨胀，
  先查重复 key（`grep -c '"同一个key"'`）再信任报告。
