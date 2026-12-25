# Lumen 界面与交互整体改造方案（Aurora 版）

> 状态：已落地（2026-12-22，第二轮）。本文既是可执行的改造方案，也是改动索引与验证记录。
> 约束：保持 Lumen 作为 **Go 专用桌面编辑器（Gio）** 的定位；不新增第三方依赖；功能只增不减；所有改动可通过 `go test ./...`、基准与 `-screenshot` 截图复核。

## 1. 目标

| 维度 | 要求 | 结果 |
|---|---|---|
| 视觉 | 简洁、美观、现代、有辨识度 | 原创 **Aurora** 设计语言：深色 "Midnight Aurora" / 浅色 "Porcelain Mist"、青绿—长春花蓝品牌渐变、柔和低眩光语法色、**悬浮岛屿（Islands）**布局，告别 VSCode 式硬边分区 |
| 对齐 | 图标与文字在同一水平线 | 根因修复：移除 0.28em 文字下移补丁；`uiLabel` 清除 `Min.Y` 防止固定行高把文字压到顶部；16 网格图标统一光学中心；修复树行双重偏移与 gvcode 当前行高亮遮挡行号 |
| 布局 | 清晰、窗口自适应 | 三档断点（< 820dp 紧凑 / ≥ 1080dp 宽屏 / < 620dp 矮窗）：侧栏浮层抽屉、头部收敛、状态栏折叠、标签截断、分屏堆叠、欢迎页双栏/单栏 |
| 编辑 | 代码编辑、语法高亮、文件管理、运行/编译、错误提示 | 全部保留；面包屑右侧 Go「运行 / 测试」、标签类型徽标 + `+`、资源管理器筛选、状态栏可点击行列号、新图标体系 |
| 响应速度 | 加载快、交互跟手 | 按键路径 1.30ms → ≈0.5–0.6ms、分配 969KB → 124KB；打开 1500 行 Go 文件 20.1ms → 4.3ms、分配 35.3MB → 2.36MB；搜索侧栏每帧 0 B/op 缓存 |
| 易维护 | 结构清晰、有测试 | `design.go`（令牌/渐变/岛屿/语义色）、`layout_responsive.go`（断点）、`icons.go`（图标系统）、`redesign_test.go` + `alignment_test.go`（行为与对齐契约） |

## 2. 本轮反馈与根因审计

用户反馈：**① 很多图标和文字不在一条水平线上；② 深浅配色不舒适、不好看；③ 界面过于像 VSCode，希望做出更现代、优美的 IDE 标杆。**

逐项定位到的真实原因：

1. **文字被统一下移了 3–4px**：旧 `widgets.go` 的 `uiLabel` 把字形向下偏移 `0.28em` 作为"光学修正"，而图标按文字盒中心对齐 → 图标看起来永远偏高；多处（命令面板放大镜、抽屉标签）还各自写了手动 nudge 补偿。实测 Outfit 12sp 文字盒中心与视觉墨迹中心原本只差 0.2–0.3px，补丁本身是错的。
2. **固定行高把文字压到顶部**：大量行使用 `gtx.Constraints.Min.Y = 行高; layout.Flex{Alignment: Middle}`。Gio 的 Flex 会把 `crossMin` 传给每个 Rigid 子项，`widget.Label` 把自身盒高撑满行高，但**字形始终从盒顶绘制** → 文字贴顶、图标/胶囊居中，视觉错位（欢迎页按钮、最近文件行、状态栏胶囊、抽屉标签、筛选输入、树行等均受影响）。
3. **树行图标双重偏移**：`treeRow` 的 16dp 槽位既被 Flex 垂直居中，又在内部再次 `op.Offset((行高-16)/2)`，图标比文字低约 5px。
4. **当前行高亮盖住行号**：gvcode fork 在 gutter 布局**之后**绘制整行高亮（含 gutter 区域），当前行行号被整条色块覆盖，第一行行号长期"消失"。
5. **空状态偏左**：`layout.Center.Layout` 只在父级 `Min` 宽度内居中；抽屉/侧栏中 `Min.X=0` 时 `emptyState` 贴左显示。
6. **配色问题**：深色为近黑蓝底 + 高饱和琥珀强调，浅色为纯白 + 冷蓝灰；语法色与 UI 强调色撞色，长时间使用偏刺眼；整体仍是 VSCode 的"硬边面板 + 活动栏整条高亮"结构。
7. 另有截图/自动化小缺陷：`fitNativeWindow` 恢复上次窗口尺寸时覆盖了 `-width/-height`，导致紧凑尺寸截图实际拿到 1440×900。
8. **hover 卡片标题压住文档首行**：`hoverOverlayView` 在整卡 `Exact` 约束下直接布局标题行，标题带继承了整卡高度并被 `Flex{Middle}` 垂直居中，「文档提示」正好画在文档第一行上；分隔线也画到了卡片顶端。已改为把标题带约束为 `headerH`、在 `headerH-1` 画分隔线，并补上信息图标。

## 3. Aurora 设计语言

### 3.1 色板（`theme.go`）

**深色 "Midnight Aurora"**：蓝墨画布 + 柔光岛屿，避免纯黑与高饱和原色。

| 令牌 | 值 | 用途 |
|---|---|---|
| `BgDeep → CanvasEnd` | `#0a0e15 → #0d1422` | 画布垂直渐变（岛屿间隙可见） |
| `Bg` | `#0f141d` | 编辑器卡面 |
| `Surface / Surface2 / Surface3 / SurfaceHi` | `#141b26 / #1a2230 / #232d3f / #1a2232` | 岛屿卡片 / 抬升控件 / 悬停 / 浮层卡片 |
| `Line / LineSoft` | `#2a3548 / #1d2635` | 描边与分隔发丝线 |
| `Text / TextDim / TextFaint` | `#e8eef7 / #a9b5c9 / #8492a8` | 三级文字层级 |
| `Accent / Accent2 / AccentAlt` | `#5fd9c8 / #8aeee2 / #8ea2ff` | 青绿主强调 / 悬停 / 长春花蓝辅强调 |
| `GradFrom → GradTo` | 青绿 → 青绿与紫蓝 58% 混色 | 品牌渐变（主按钮、Logo 环、进度线） |
| `OnAccent` | `#071119` | 渐变上的深墨文字（自动按亮度切换） |
| `Ok / Warn / Err / Info` | `#74d9a4 / #f2b482 / #f58e9e / #8cc1f8` | 语义色（柔化粉彩） |
| `Shadow` | 深蓝黑 25% | 岛屿两层环境阴影 |

**浅色 "Porcelain Mist"**：雾面瓷白画布 + 纯白岛屿 + 深青/靛蓝强调，避免纯白大面积与刺眼蓝色。

| 令牌 | 值 |
|---|---|
| `BgDeep → CanvasEnd` | `#e9edf3 → #eff2f7` |
| `Bg` | `#f9fafc` |
| `Surface / Surface2 / Surface3 / SurfaceHi` | `#ffffff / #f2f5f9 / #e7ecf3 / #ffffff` |
| `Line / LineSoft` | `#d7dfe9 / #e6ebf2` |
| `Text / TextDim / TextFaint` | `#1c2430 / #4b586c / #617085` |
| `Accent / Accent2 / AccentAlt` | `#0b7a72 / #075f59 / #4659d8` |
| `GradFrom → GradTo` | 深青 `#0b7a72` → 深靛 `#4659d8`（白字对比度 ≥ 4.5:1） |

- 任意用户强调色在浅色下仍由 `readableAccentOnLight` 压暗至 ≥ 4.5:1；`OnAccent` 按强调色亮度自动取深墨或白色，渐变两端与悬停两端都通过对比度断言。
- 旧默认琥珀 `#f0b03c` 在读取设置时迁移为新的青绿默认；新的强调色预设为青绿、紫蓝、珊瑚、蜜金、玫瑰（`accentPresets`）。
- `AccentSoft/AccentLine/AccentGlow/FocusRing/Hover` 仍为**显式不透明混色**（Gio 线性空间下低 alpha 会发灰/过曝）；欢迎页的点阵纹理也因此用不透明混色逐点衰减，而不是低 alpha 渐变。

### 3.2 语法配色

| 作用域 | 深色 | 浅色 |
|---|---|---|
| keyword / builtinType | `#c3a8fa` 薰衣草 | `#6a4cc7` 紫罗兰 |
| string / importPath | `#9fdcb2` 薄荷 | `#2e7d4f` 森林绿 |
| number | `#f3b88f` 蜜桃 | `#b25a24` 陶土 |
| function / link | `#8ac9f9` 天蓝 | `#2a5cb3` 石板蓝 |
| type | `#7ddcd6` 水青 | `#0b7a73` 深青 |
| comment | `#7d8ba4`（斜体仅浅色） | `#627083` 斜体 |
| property / key / constantName | `#e2a9d8` 丁香 | `#8a3f9e` 梅紫 |
| builtin | `#f3c481` 暖金 | `#a04b21` 赭石 |
| constant | `#f2ad98` 暖珊瑚 | `#8a3f9e` |
| package | `#e4d39b` 沙金 | `#7a5a12` |
| operator / punctuation | `#aeb9cc` | `#2b3442` |

所有 token 在各自编辑器底色上的对比度由 `TestThemeTextTokensMeetContrast` 强制 ≥ 4.5:1（正文 ≥ 7:1）。

### 3.3 形状、字号与光感

- 圆角阶梯 `radiusSm 6 / Md 10 / Lg 14 / Xl 18`；岛屿卡片统一 14dp 圆角 + 1px 描边 + 双层环境阴影 + 深色顶部 1px 玻璃高光。
- 高度令牌：header 48、tabBar 38、breadcrumb 30、status 28、activity rail 52（磁贴 38）、sidebar header 42、tree row 26。
- 字号阶梯：10 / 11 / 12 / 13 / 14 / 32sp，较上一轮整体放大一档，提升中文与代码可读性。
- 渐变用于**品牌与主动作**：Logo 渐变环、主按钮、进度线、激活态小指示条；`fillGlow` 为欢迎页 Logo 与主按钮提供无模糊的柔和光晕。

## 4. 对齐契约（根治"图标和字不在一条线"）

1. **`uiLabel` 保持自然高度**（`widgets.go`）：`Layout` 入口清除 `Min.Y`，`mono`/`txtRaw` 统一返回 `uiLabel`。这样固定行高 Flex 中，文字盒高 = 实际字形盒高，`Flex{Alignment: Middle}` / 居中宏能把文字、图标、胶囊对齐到同一中线；不再有任何字形偏移补丁。
2. **图标 16 网格居中**（`icons.go`）：每个图标在 16×16 网格的 (8,8) 设计并留 2 单位光学边距；`iconCanvas.pt(8,8)` 恰为布局盒中心（含非正方形盒），导出 `TestIconGridIsCentred` 与 `TestTextAndIconShareOpticalCenter`（验证 10–14sp Outfit/中文回退/等宽字体的视觉中心与盒中心偏差 ≤ 1.2px）。
3. **树行槽位单次居中**：文件/文件夹徽标使用固定宽度 × 行高的槽位，图标只在槽位内居中一次；缩进参考线 x 坐标对齐父级箭头中心。
4. **空状态显式测量居中**：`emptyState` 先测量内容块，再在可用区域内手动居中，不依赖父级 `Min`。
5. **清除手动 nudge**：命令面板放大镜、抽屉标签等处的"光学 nudge"全部移除。
6. **gvcode 当前行高亮移到 gutter 之前绘制**（`third_party/gvcode/editor.go`）：行号不再被高亮色块覆盖，同时给行号留出清晰层级（非当前行 56% 透明度、当前行 86% 混色）。

## 5. 统一图标系统（`icons.go`）

- **风格**：16×16 网格、1.5 单位线宽、圆头端点（Gio `clip.Stroke` 无圆头，`iconPen` 在标记的端点/拐点补小圆点）、闭合路径/填充形状（播放三角、月亮、星芒）。
- **44 个 UI 图标**：资源管理器（圆角文件夹）、搜索、Git 分支、运行调试（圆环播放）、滑杆设置、底部/左侧面板、最小化/最大化/还原/关闭、上下左右箭头、播放、勾/勾选圆、加号、新建文件/文件夹、文件夹开合、Git 文件夹、刷新（圆弧+箭头）、告警/信息、保存、日/月、代码、终端、圆点、垃圾桶、星芒、瓢虫、盾牌勾、键盘、右箭头、水平/垂直分屏、关闭分栏、文件。
- **文件类型彩色徽标**（`drawFileBadge`）：圆角着色瓷片 + 类型纹章 —— Go 的「G」弧、JSON 花括号、YAML 列表点、Markdown「M」、图片山日、锁、通用文本行；深浅主题各自配色，激活/非激活自动降低饱和度；供标签页、资源管理器、搜索分组、最近文件共用。
- 旧 `drawXxxIcon` 方法保留为薄封装，命令面板/品牌菜单的字符串图标名在 `drawMenuIcon` 中统一映射；移除所有手写的旧路径实现。

## 6. 布局与组件改造（Islands）

### 6.1 工作台骨架
- 根背景为 `BgDeep → CanvasEnd` 垂直渐变；活动轨透明浮在画布上；**侧栏是独立圆角卡片**（右缘 6dp 间隙 + 可拖动分隔条）；**编辑器是另一张圆角卡片**（右 8dp / 下 4dp 边距）；底部抽屉作为编辑器卡片内部的下半区（`Surface` 底 + 发丝线），共用卡片圆角裁切。
- 紧凑模式：侧栏为带 6dp 内缩的悬浮抽屉卡片 + 半透明遮罩（遮罩从卡片右缘开始）；活动轨保持可点。

### 6.2 头部（48dp）
- 左：**渐变环 Gopher 品牌磁贴**（36dp）+ 工作区胶囊（30dp 高，文件夹图标 + 名称 + 下箭头）；空白仍可拖动窗口。
- 中：命令光束（32dp 胶囊、放大镜 + 占位文字 + `F1` 键帽），悬停描边变为强调色。
- 右：搜索（紧凑模式）、侧栏/面板开关（开启时为强调色软底磁贴）、发丝分隔线、三枚 42dp 幽灵窗口按钮（关闭悬停为柔和红底，不再是刺眼色块）。

### 6.3 标签与面包屑
- 标签 32dp 胶囊：类型徽标 + 名称（13sp）+ 未保存圆点 + 20dp 圆形关闭按钮；**活动标签**为 `Surface2` 抬升胶囊 + 发丝描边 + 底部渐变下划线；非活动悬停 `Hover`；右端 28dp `+` 幽灵按钮。
- 面包屑 30dp：12sp 文字 + 10dp 箭头分隔图标；Go 操作改为 **渐变小胶囊「运行」**（带柔光）+ **幽灵胶囊「测试」**（勾选圆图标）；紧凑模式只显示图标；分栏关闭按钮为幽灵图标。

### 6.4 活动轨、侧栏与资源管理器
- 活动轨：38dp 圆角磁贴，选中 `AccentSoft` + `AccentLine` 描边 + 强调色 20dp 图标；悬停 `Surface` 卡片 + 描边；Git 变更数为渐变/强调色数字气泡；悬浮提示为 26dp 胶囊。
- 侧栏头部：3×15dp 渐变竖条 + 13sp 标题 + 文件数胶囊；操作按钮 28dp 幽灵图标。
- 文件名筛选：32dp 圆角输入框（`Surface2` + 发丝边 + 聚焦时 `FocusRing` + 内嵌放大镜 + 清除按钮）。
- 树行：8dp 圆角选中胶囊 + 左侧渐变竖条；缩进参考线；16dp 文件夹/文件徽标；活动/选中 500 字重。
- 状态栏（28dp，透明浮于画布）：分支胶囊（青绿软底）+ 路径弹性截断 + 居中消息 + 问题胶囊（语义色软底）/blame/忙碌胶囊/行列号胶囊（点击转到行）/语言/调试/ LSP。

### 6.5 欢迎页
- 宽屏两栏（Hero + 自动高度卡片）；窄屏（< 560dp）缩小 Logo 磁贴与间距，使最近卡片在 480×640 下仍可见。整页可滚动。
- Hero：**渐变环 + 光晕的 80dp Logo 磁贴**、32sp 标题 +「Go 专用编辑器」胶囊、13sp 定位语、能力 chips（星芒/瓢虫/盾牌/终端 4 枚带图标胶囊，窄屏 2×2）、渐变主按钮 + 幽灵次按钮、键帽快捷键条（F1 / Ctrl+P / Ctrl+Shift+F / F5，按宽度自动裁剪）。
- 卡片：最近工作区/最近文件行（42dp，悬停胶囊、30dp 图标瓷片或文件徽标、路径、箭头）；无最近记录时显示带键帽的快捷键表。
- 画布右上有极淡的点阵纹理（不透明混色逐点衰减），呼应"光"的品牌意象而不抢内容。

### 6.6 浮层与次级界面
- 统一卡片：`SurfaceHi` + 18dp 圆角 + 描边 + 阴影（`cardAtPx`），遮罩为深墨 54% 透明。
- 命令面板：18dp 放大镜 + 15sp 输入 + Esc 键帽；38dp 结果行（选中 `AccentSoft` 胶囊 + 强调描边 + 强调图标，右侧等宽快捷键）；底部键帽提示（`↑↓ 选择 / Enter 执行 / Esc 关闭`）。
- 设置：15sp 标题、带焦点环搜索框、新分段控件（28dp 圆角胶囊）、开关胶囊、五个新强调色圆点。
- 快捷键面板：15sp 标题、分组强调竖条、34dp 行 + 键帽显示；底部键帽提示与列表严格分区。
- 关于 / 工作区菜单：新标题层级、渐变主按钮、圆角列表行、键帽页脚；卡片高度自适应修复了旧版底部按钮被裁切的问题。
- 查找栏：32dp 圆角输入（聚焦环）、上下切换/关闭图标按钮、幽灵「替换 / 全部替换」、紧凑开关（Aa / ab / .*）、键帽提示。
- 右键菜单：212dp 宽、31dp 行、`SurfaceHi` 卡片 + 阴影、悬停 `AccentSoft` 胶囊。
- Toast：右下角悬浮胶囊（40dp、13dp 圆角、语义图标 + 文本 + 柔和描边与阴影），随语义显示成功/警告/错误/信息。
- 终端标签条：28dp 圆角胶囊（活动 `Surface2` + 描边 + 600 字重）、`+` 图标与关闭图标统一。

### 6.7 响应式断点（`layout_responsive.go`，保持不变并适配新外壳）

| 断点（dp） | 行为 |
|---|---|
| `width < 820`（Compact） | 侧栏 → 浮层抽屉（遮罩/关闭按钮/选中文件后收起；首帧自动折叠）；头部隐藏命令光束改为搜索图标；隐藏工作区芯片；状态栏隐藏 blame/空格/语言/LSP；面包屑 ≤ 3 段、Go 操作仅图标；标签名上限 104dp；分屏强制纵向；底部面板高度预算收紧（最小 104dp、最大 58% 列高） |
| `820 ≤ width < 1080` | 标准：停靠侧栏、头部命令光束（≤ 440dp / 36% 窗宽） |
| `width ≥ 1080`（Wide） | 欢迎页双栏；`≥ 900dp` 显示工作区芯片 |
| `height < 620`（Short） | 欢迎页强制单栏可滚动；底部面板最小高度收缩 |

截图/自动化模式下 `fitNativeWindow` 忽略上次保存的窗口几何，保证 `-width/-height` 生效。

## 7. 性能（沿用并复核）

- 单次 `analyzeGoSource` 扫描产出高亮 token + 诊断；ASCII 快速路径；互斥复用扫描缓冲；`runMarkers` 手写行首解析；诊断复用缓冲区快照；搜索侧栏行缓存每帧 0 分配。
- 本地 gvcode fork 两处最小补丁：`TextView.SetCaret(0,0)` 快路径（跳过全文档假布局）；当前行高亮改到 gutter 之前绘制（行号不再被遮挡）。
- 基准（Intel Core Ultra 5 125H / Go 1.27.4 / windows-amd64，`-benchmem`）：

| 基准 | 改造前 | 当前 |
|---|---|---|
| `BenchmarkOnEditorChange`（1200 行 Go 按键同步路径） | 1.30 ms，969 KB，2457 allocs | ≈0.50–0.62 ms，124 KB，1224 allocs |
| `BenchmarkOpenGoFile`（1500 行 Go 打开 + 关闭） | 20.1 ms，35.3 MB，90,723 allocs | 4.2–4.4 ms，2.36 MB，7013 allocs |
| `BenchmarkSearchResultRowsCached`（12 文件 × 20 命中） | 每帧重建 map/切片 | 27–31 ns，0 B，0 allocs |
| `BenchmarkWorkbenchFrame`（1440×900 整帧，新增基准） | — | ≈0.72 ms，1553 allocs（含新图标、圆角岛屿与待机绘制开销） |
| `BenchmarkGoAnalyzeSource/ASCII`、`/CJK`（新增） | — | 1.8 ms / 2.2 ms（20k tokens） |

## 8. 改动文件索引

| 文件 | 说明 |
|---|---|
| `internal/app/theme.go` | Aurora 深浅色板、语法色、渐变与 `OnAccent`、`CurrentLine`、`Shadow`，旧默认强调色迁移 |
| `internal/app/design.go` | 圆角/高度/字号令牌、`fileIconTint`、`fillGradient*`/`fillGlow`/`island`、`statusToneOf` |
| `internal/app/icons.go` | 新图标引擎（`iconCanvas`/`iconPen`/`iconID`/`drawIcon`）、44 个图标、文件徽标、旧方法适配与菜单图标映射 |
| `internal/app/widgets.go` | `uiLabel` 对齐契约（清 `Min.Y`、无字形偏移）；`mono`/`txtRaw` 统一返回 `uiLabel`；`countPill` |
| `internal/app/view_shell.go` | 岛屿头部（渐变环品牌、工作区胶囊、光束、幽灵窗口/开关）、胶囊标签栏、`+` 按钮 |
| `internal/app/window_controls.go` | 图标化窗口按钮与柔和悬停 |
| `internal/app/view_workbench.go` | 岛屿 `workbenchColumn`/`editorColumn`/`sidebarPane`/`vscodePanel`、浮层抽屉、活动轨磁贴、面包屑与渐变 Go 操作、筛选框、搜索过滤 chip、键帽/提示 |
| `internal/app/view_status.go` | 透明状态栏、分支/问题/行列号/标签胶囊、新 `textField`（居中输入 + 焦点环） |
| `internal/app/view_overlays.go` | 树行、命令面板、`cardAtPx`、设置/快捷键/关于/工作区/抽屉标签/空状态/上下文菜单辅助、分段与开关控件 |
| `internal/app/view_editor.go` | 响应式欢迎页、点阵背景、渐变主按钮、最近列表、快捷键条 |
| `internal/app/find.go` | 新查找/替换浮层（键帽提示、紧凑开关、图标按钮） |
| `internal/app/context_menu.go` | 现代右键菜单卡片与悬停胶囊 |
| `internal/app/hover_ui.go` | 悬停卡片岛屿化；标题带固定高度修复（不再压住文档首行） |
| `internal/app/terminal_tabs.go` | 终端标签条胶囊化与图标按钮 |
| `internal/app/feedback.go` | 新 Toast 胶囊、忙碌胶囊与渐变进度线 |
| `internal/app/menu.go` / `about.go` / `translations.go` | 品牌菜单卡片、关于卡片标题与高度、新增文案英文翻译 |
| `internal/app/app.go` | 画布渐变、遮罩深度、截图模式忽略保存窗口几何、无头持久化保护 |
| `third_party/gvcode/editor.go` | 当前行高亮在 gutter 之前绘制（行号可见） |
| `third_party/gvcode/textview/text.go` | `SetCaret(0,0)` 快路径 |
| `internal/app/alignment_test.go` | 文字/图标光学中心、图标网格居中、全图标渲染冒烟、默认色与渐变对比度、旧强调色迁移测试 |
| `internal/app/redesign_test.go`、`bench_test.go`、`theme_test.go` | 响应式/缓存/分析/对比度测试与基准（随新令牌与断点更新） |

## 9. 验证

1. `gofmt -l internal third_party main.go` 无输出；`go vet ./...` 无告警；`go test ./... -count=1` 全部通过（`internal/app` 约 64s）。
2. 新增/更新的对齐与主题测试：`TestTextAndIconShareOpticalCenter`、`TestIconGridIsCentred`、`TestIconSetRendersWithoutPanic`、`TestThemeDefaultsAndGradient`、`TestThemeTextTokensMeetContrast`（深浅全部 token 与渐变两端对比度）、`TestAccentPresetsReadableOnLightTheme`。
3. 截图复核（`-screenshot`，1440×900 / 760×640 / 480×640，深/浅主题与英文 UI）：编辑页、欢迎页、命令面板、设置、快捷键、关于、工作区、查找、问题抽屉、终端、Git、菜单、紧凑编辑/抽屉/欢迎。
4. 文档图片已刷新：`docs/assets/editor.png`、`light.png`、`welcome.png`、`palette.png`、`settings.png`、`terminal.png`、`compact.png`（保留并更新），以及 `keys.png`、`about.png`、`workspace.png`、`find.png`、`menu.png`、`search.png`、`tree.png` 等。

## 10. 后续可扩展

- 活动轨图标拖拽排序、可折叠侧栏分区、底部面板标签溢出滚动。
- 欢迎页/空状态增加更丰富的插画或 3D Gopher 动效（Gio 下需自绘着色器）。
- 编辑区 Mini-map 与内联 blame 批注。
- 将 `BenchmarkWorkbenchFrame` 纳入 CI 趋势对比，防止整帧回退。
