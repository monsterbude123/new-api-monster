# 冲突六模式与批量解法

来源：2026-12-07 合并 origin-main（40 冲突：37 内容 + 3 modify/delete）实测归纳。
先给全部冲突分类再动手；同模式批量处理，不要逐文件现想。

| 模式 | 识别信号 | 解法 | 本仓实例 |
|---|---|---|---|
| P1 独立新增（import/常量/独立函数） | 两侧各加不同符号，互不引用 | 全保留；import 按字母序合并，去重 | context_key.go 双常量；3 个 relay handler 的 import 冲突用一条 perl 循环批量解 |
| P2 同点双函数 | 两侧在同一位置各自加了完整函数 | 拼接双方，各自补闭合括号（共享 `}` 只归一侧，另一侧新补） | relay_error_test.go / engine_test.go / task_plugin_test.go / channel-test.go |
| P3 同函数双意图 | 两侧改同一函数的不同方面 | 逐意图合并进同一函数体，语义互斥时选符合合并目标的一侧并在注释记取舍 | controller/relay.go（upstream Reply + fork attempt 槽位）；distributor.go（provider 路由 + 并发上限发布） |
| P4 语义互斥契约 | 两侧对同一行为给出矛盾实现 | 选 fork 契约（合并目标是 upstream 并入 fork），注释注明「fork keeps X; upstream does Y」 | channel.go 读时清库 vs 读不回写；ShouldDisableChannel 豁免位置 |
| P5 rename/move 冲突 | 冲突标记带 `HEAD:old-path` vs `origin-main:new-path` | upstream 搬迁为准；fork 对旧路径的改动**先提取 diff** 再套用到新位置；新位置由 aliases/注册表承接的，符号加进 alias 文件 | docs/plugin-api→pluginkit（内容移植）；pkg/jsplugin→pluginkit（openai_audio 注册进 pluginkit/routing.go + aliases.go 补桥） |
| P6 modify/delete | 一侧删一侧改 | 删除方赢得位置；改动方的意图搬到删除方的新位置（同 P5 后半） | docs/plugin-api/v1.* 三件 |

## 反例（照做会返工）

- **验证行号后按旧区间删除**：routing.go 验证 `ProtocolOpenAIAudio` 在 102/115/118 行，
  随后 `sed '18,230d'` 把区间内的协议注册一并删掉，编译期才暴露。任何大区间删除后必须
  `git grep` 区内关键符号，数量对不上立即回补。
- **共享闭合括号两侧都当自己的**：P2 拼接后共享 `}` 归最后一侧，前面每侧自补 `}`；
  漏补 = 下一函数被吞进上一函数体。解完每个文件 `gofmt -l` 当场暴露。
- **测试文件两侧各自以共享片段结尾**：relay_error_test.go 两侧末尾共享 4 行导致 diff3
  把同一个测试劈成两半。解法：读双方原始版本定位「劈点」，按侧完整重排而不是二选一。
- **fork 契约让渡**：channel.go upstream 在读失败时清空并回写 setting 列，fork 的契约是
  读永不写（防一次读毁掉运维手改配置）。互斥时不折中，保留 fork 契约并注释注明差异。
