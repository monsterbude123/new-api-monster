# 主题 token 定制指南

主题 token 全部定义在 `web/src/styles/theme.css`：`:root` 是浅色模式，`.dark` 是深色模式。
`web/src/styles/theme-presets.css` 里的 `[data-theme-preset='…']` 是**用户可选预设**，优先级高于默认调色板——改 `theme.css` 改的是"出厂默认配色"，不会破坏用户在设置页选预设的能力。

## token 分组

| 组 | token | 定制时是否要动 |
| --- | --- | --- |
| 主色 | `--primary` `--primary-foreground` `--ring` | **必改**，决定按钮/链接/焦点环 |
| 次色 | `--secondary` `--secondary-foreground` | 视参考图改 |
| 中性 | `--muted` `--muted-foreground` `--border` `--input` | 跟着主色的冷暖调 |
| 语义色 | `--destructive` `--success` `--warning` `--info` | 一般保持不变，除非参考图有强语义色倾向 |
| 图表 | `--chart-1` … `--chart-5` | 建议按参考图重排，保持色相阶梯 |
| 侧边栏 | `--sidebar*` | 与主色保持同色相、不同明度 |
| 骨架屏 | `--skeleton-base` `--skeleton-highlight` | 深色模式改了背景时必须跟着改 |

`--accent` / `--sidebar-accent` / `--table-*` 在 `theme.css` 里是 `color-mix(...)` 派生值，**不要**写死，改主色即可自动跟随。

## 取色口径

参考图是深蓝科技风时（典型：藏青底 + 青色高光），推荐口径：

- **浅色模式**：主色取参考图里"品牌蓝"的中间调，明度 `L≈0.5`、彩度 `C≈0.15`、色相 `H≈250`；前景用白字保证对比度。
- **深色模式**：背景取藏青 `L≈0.20`、彩度 `C≈0.04`、`H≈255`；主色换成青蓝 `L≈0.74`、`C≈0.12`、`H≈212`，这样在深底上有足够对比。

对比度自查（WCAG）：正文与背景 ≥ 4.5:1，大字与图形 ≥ 3:1。深色模式把主色明度抬到 0.7 以上，浅色模式把主色明度压到 0.55 以下。

## oklch 写法

项目统一用 oklch：`oklch(L C H)`，L∈[0,1]，C∈[0,0.4]，H 是角度（deg）。

- 蓝 / 青：`H` 取 200–260
- 青绿 / 品牌绿：`H` 取 150–180
- 紫：`H` 取 280–320

换算速查：`oklch(0.52 0.155 253)` ≈ `#1f63c0` 一类的中蓝。

## 改完之后

改 `theme.css` 后至少跑一次前端构建确认 CSS 能编译：

```bash
cd web && bun run build
```

深浅两套主题都要看：设置页可切换主题，或者直接给 `<html>` 加/去 `class="dark"`。
