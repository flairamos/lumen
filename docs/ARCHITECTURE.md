# Lumen 架构（Gio 版）

本文描述 Gio 重写版的分层、事件模型、关键包与约束。原型与视觉规范见
[PROTOTYPE.md](PROTOTYPE.md) 和 [index.html](index.html)。

## 1. 技术栈

| 层 | 选择 |
|---|---|
| 窗口 / 渲染 / 输入 | [Gio](https://gioui.org/) v0.10（Direct3D 11 on Windows，即时模式） |
| 代码编辑器组件 | [gvcode](https://github.com/oligo/gvcode) v0.8（文本缓冲、选区、滚动、gutter、语法 token、装饰）；仓库内 `third_party/gvcode` 为最小 fork，新增 `WithOccurrenceHighlight(false)` 用于关闭“自动高亮同一单词所有出现处” |
| 语法高亮 | 标准库 `go/scanner` + gvcode `syntax.ColorScheme` |
| LSP | 自研 `internal/lsp`（JSON-RPC + Content-Length，gopls） |
| 调试 | 自研 `internal/dap`（Delve DAP） |
| 终端 | 自研 `internal/conpty`（Windows ConPTY）+ `ansi.go` 最小 VT 模型 |
| 搜索 | 自研 `internal/searchfiles`（ripgrep / git ls-files / 内置 gitignore） |
| 配置 | `settings.json`（工作区级）+ `%AppData%\lumen\state.json`（最近工作区） |

## 2. 目录结构

```
main.go              命令行参数、窗口创建、DPI 感知
app.go               App 状态、事件循环、快捷键、整体布局（Stack 分层）
theme.go             设计令牌（UI + Syntax）→ material.Theme + gvcode ColorScheme
widgets.go           布局/绘制辅助（clickable、card、iconButton、flexFill、文本光学居中…）
translations.go      中英文界面文案（精确匹配 + 动态状态前缀）
completion_lsp.go    gopls 补全桥接与补全弹窗（gvcode addons/completion）
view_shell.go        光轴（header，兼作自定义标题栏）
window_controls.go   无边框窗口的缩小/放大/关闭按钮与拖动区域
menu.go              Logo 下拉菜单、菜单图标与工作区树的文件/文件夹图标
view_status.go       光带、文本输入、图标绘制（search/git/gear/chevron）
view_overlays.go     全部覆盖式浮层 + 卡片定位
view_editor.go       编辑器区域、gutter（运行/断点/停止行）、欢迎页
lexer.go             Go 语法 token、运行标记扫描、parse 诊断
files.go             标签页、文件读写、文件树、命令面板模型、问题聚合
editor_lsp.go        gopls 生命周期与编辑器联动（诊断/格式化/定义）
lsp_service.go       gopls 服务层（由 internal/lsp 封装）
debug_service.go     dlv dap 控制器（会话、断点、栈、变量、事件）
debug_ui.go          调试工具栏、调用栈、变量面板
terminal.go          ConPTY 终端面板（输入行、历史、滚动、配色）
ansi.go              termScreen：SGR/CSI 最小 ANSI 解析
quality.go           go vet / staticcheck 运行与问题解析
workspace_state.go   最近工作区、打开/切换/关闭工作区、文件夹选择队列
git_status.go         Git 仓库/分支/ahead-behind/porcelain 状态解析
git_exec_windows.go   git 子进程（隐藏控制台、stderr 捕获、超时）
git_actions.go        暂存/提交/获取/拉取/推送的异步动作
git_ui.go             源代码管理高页面（分支侧栏、分组变更、提交框、同步按钮）
folderpicker_windows.go Windows 原生文件夹选择器（SHBrowseForFolderW）
hover_ui.go          LSP 悬停卡片
folding.go           代码块折叠（Go scanner 找块、折叠显示、只读还原）
capture_windows.go   -screenshot 的窗口截图（GDI）
screen_windows.go    光标显示器工作区、DPI、Win32 窗口定位
third_party/gvcode   gvcode v0.8.2 的最小本地 fork（occurrence 高亮开关）
```

## 3. 事件循环与布局

`main` 在 `app.Main()` 之前调用 `enableHighDPI()`，然后创建 `app.Window`。事件循环：

```
for {
  e := w.Event()
  switch FrameEvent:
     gtx := app.NewContext(&ops, e)
     应用焦点请求 → 快捷键 → 浮层按键 → 轮询外部文件变更
     layout(gtx)            // 绘制一帧
     e.Frame(gtx.Ops)
}
```

根布局是一个 `layout.Stack`：

1. 主列：光轴 52dp → 标签行 38dp → 编辑器（Flexed）→ 光带 28dp。
2. 浮层：当任一浮层打开时叠加全屏点击遮罩 + 卡片；卡片使用 `op.Offset` 绝对定位，
   **不参与主列布局**，因此打开/关闭不会移动编辑器。

覆盖式浮层使用半透明遮罩（黑 55–70% 透明度）和不透明卡片表面、1px 描边与投影来近似原型
`backdrop-filter: blur()` 的毛玻璃层次。Gio 不提供 CSS 式背景滤镜，卡片保持不透明以保证
代码与表单可读性，这是与 `index.html` 的一处有意偏差。

Gio 的事件是帧驱动的；异步来源（LSP 诊断、DAP 事件、ConPTY 输出）通过
`Window.Invalidate()` 或 `op.InvalidateCmd` 唤醒下一帧。

### 点击与焦点

- `widget.Clickable` 在 `Layout` 内部先消费事件，因此子组件里直接调用
  `Clicked` 永远为 false。`widgets.go` 的 `clickable` 包装在布局前把点击结果写入
  帧内 map，回调通过 `clickedState(clk)` 读取（见 129 行的注释）；点击成功时还会
  `gtx.Execute(op.InvalidateCmd{})` 请求下一帧，否则布局期间改变可见性（如关闭底部
  抽屉）可能停留在旧画面。
- 快捷键用 `gtx.Event(key.Filter{...})` 且不限定 `Focus`，在编辑器处理按键前截获；
  F1、保存、调试步进等都不会被编辑器吞掉。
- 浮层输入框打开时把 `a.focusTag` 设为对应 `widget.Editor`，事件循环在下一帧执行
  `key.FocusCmd`。

## 4. 设计令牌与主题

`theme.go` 定义 `UI`（背景/表面/文字/强调色/语义色）和 `Syntax`（关键字、字符串、
注释、函数、类型……）。深色取原型 `index.html` 的数值；浅色在原值基础上提高了
对比度（正文/次级/注释/行号），并在浅色下自动压暗用户强调色，保证 WCAG 可读性。

`colorScheme()` 把 `Syntax` 转成 gvcode 的 `syntax.ColorScheme`；`newUI()` 的令牌同时
驱动手绘界面与 `material.Theme`（Palette、字号、字体）。

字体通过 `fonts.go` 以 `go:embed` 内置 `assets/fonts/`：界面用 Outfit（300–700），
代码用 JetBrains Mono（400/500/700）。启动时用这些 face 构建 `text.Shaper` 并赋给
`material.Theme.Shaper`；typeface 列表仍保留 `Microsoft YaHei UI` 等系统字体作为
CJK/符号回退，因此离线也有完整中文渲染。

## 5. 编辑器接入

每个标签页持有一个独立的 `gvcode.Editor`：

- `WithFont(monoFont())`、`WithLineHeight(0, 1.62)`、软 Tab、括号/引号配对；
- `WithDefaultGutters()` 行号 + `marksGutter`（16dp）绘制运行 ▶、断点 ●、调试停止行；
- `WithColorScheme(colorScheme(...))` 与设计令牌一致；
- `Update(gtx)` 返回 `ChangeEvent` 时标记 dirty、重算语法 token、通知 LSP didChange；
- `WithOccurrenceHighlight(false)` 关闭 gvcode 默认的“光标所在单词/选中文本在全文的其他出现处”高亮；
- gutter 标记按 `Paragraph.StartY - Ascent - leading/2` 换算行盒顶部，保证 ▶/●/停止行与文本行严格对齐；
- Go 高亮：`lexer.go` 用 `go/scanner` 产出 byte offset → rune offset 的 token，
  再传给 `SetSyntaxTokens`（关键字/字符串/数字/注释/函数/类型/内建/运算符）；
- gutter 点击通过 `gutter.InteractiveGutter.HandleClick` 路由到 `runMarker` 或
  `toggleBreakpoint`。

运行标记：`runMarkers` 用正则找到 `func main`、`TestXxx`、`BenchmarkXxx`，
点击后在终端中执行 `go run .` 或 `go test -run ^Name$ .`。

## 6. 服务层

### LSP（`lsp_service.go` + `internal/lsp`）

启动 `gopls`，Initialize/Initialized；打开/修改/保存/关闭文档；诊断通过
`textDocument/publishDiagnostics` 进入快照，UI 在 `updateProblems()` 轮询读取并
渲染到 header 计数、问题抽屉与状态栏。`formatActive()` 请求文档格式化，把
LSP `TextEdit`（UTF-16 行列）转成 rune offset 后倒序替换，实现保存时格式化。
`goToDefinition()`/`requestHover()` 使用同样位置转换。全文同步换实现简单，
大文件带宽/分配较高（已知限制）。

### DAP（`debug_service.go` + `internal/dap`）

启动 `dlv dap --listen=127.0.0.1:<port>`（隐藏控制台），按 Delve 支持的方式把
目录/文件解析为 `debug` 模式、可执行文件为 `exec`；Initialize → Launch →
SetExceptionBreakpoints → ConfigurationDone。后台 goroutine 消费 DAP 事件，
更新 snapshot；UI 每帧读取 `Snapshot()`，停止后异步 `Refresh()` 拉取栈/作用域/变量。
断点表跨会话保留，`Stop()` 断开并终止调试目标。

### 终端（`terminal.go` + `internal/conpty` + `ansi.go`）

`conpty.Start(Config{Command, Cwd, Cols, Rows})` 创建伪终端；后台读循环把原始字节
喂给 `termScreen`（SGR/CSI/回退/清行、4000 行 scrollback），UI 逐行渲染样式段。
输入行 Enter 时：空闲则 `cmd /c line`，运行中则写 PTY；Ctrl+C 发送 `\x03`。
运行标记与 `-exec` 都通过同一面板执行。

### 搜索（`internal/searchfiles`）

优先 `rg --json`，其次 `git ls-files` 候选集，最后内置 gitignore walker；
统一返回命中行/列/行文本，UI 显示路径、位置与命中行。

### 质量（`quality.go`）

顺序执行 `go vet ./...` 与 `staticcheck ./...`（可配置路径或 PATH），解析
`path:line:col: message` 并入问题列表；支持保存时自动执行。

## 7. 窗口、DPI 与截图

- 窗口使用 `app.Decorated(false)`：没有系统标题栏，52dp 光轴就是标题栏。缩小 / 放大(还原) / 关闭
  按钮位于同一行最右侧，关闭走 `system.ActionClose`，最小化走 Win32 `ShowWindow`。
  放大通过保存当前外框并 `SetWindowPos` 到当前显示器工作区实现（Gio 的 Windows 后端不处理
  `SW_MAXIMIZE`，且在帧回调里同步改窗口几何会被平台的帧记录回滚，因此放到 goroutine 里延迟 20ms 执行）。
- 空白的标题栏区域与标签行空白处注册 `system.ActionInputOp(ActionMove)`，由系统提供拖动
  （双击可最大化）；窗口边缘由 Gio 的 custom-decoration 命中测试提供缩放边框。
- `enableHighDPI()` 在创建窗口前声明 per-monitor DPI v2，否则 Gio 读到的显示器尺寸
  会是被 Windows 虚拟化过的数值。
- 收到 `app.Win32ViewEvent{HWND}` 后，`fitNativeWindow` 先把窗口移到鼠标所在显示器，
  等 DPI 变化落定后用 `SetWindowPos` 按该显示器物理工作区精确调整大小/居中；
  放不下则最大化。尺寸来自 `screen_windows.go` 的 `GetMonitorInfoW` + `GetDpiForMonitor`。
- `appicon_windows.go` 把 `assets/icon.ico` 写到临时文件后用 `LoadImageW` 载入 16/32px
  图标，再以 `WM_SETICON` 写入窗口，因此任务栏和 Alt+Tab 显示重绘的 Lumen 标记。
- `-screenshot`：等窗口显示后先 `SetWindowPos(HWND_TOPMOST)` + `SetForegroundWindow`，
  再从桌面 DC 按 client origin 取图（GDI BitBlt + DIB → PNG），避免 D3D 窗口
  PrintWindow 只返回部分帧的问题。

## 8. 语言与文案

所有静态文案集中在 `translations.go`：`trExact` 翻译完整标签/格式串，`trPrefix` 处理「已打开 xxx」这类
动态状态，渲染入口 `txt()` 与输入框 hint 统一调用 `trText()`。`settings.json` 的 `language` 字段在
`applyTheme()` 中同步到全局 `uiLang`，设置面板切换后立即重绘。为了不破坏代码、文件路径和搜索结果，
翻译只做精确匹配与受控前缀替换，不对任意字符串做自由文本替换。

## 9. LSP 补全

编辑器使用 forked gvcode 自带的 `addons/completion` 会话与弹窗，`completion_lsp.go` 实现
`Completor`：`Suggest` 把 gvcode 的位置转成 LSP 请求、把 `CompletionItem` 映射成候选；
`FilterAndRank` 在本地按前缀过滤/排序。gvcode 在把 `ChangeEvent` 交给 App 之前就触发补全，
因此请求前会补发一次 `didChange`，避免 gopls 用旧文档回答导致空结果。
主题切换时 `applyEditorSettings` 会把新的 `material.Theme` 推给补全弹窗。

## 10. 持久化

- `settings.json`（工作区根）：主题、强调色、字号、Tab 宽度、编辑器开关、工具路径、
  shell、最近文件。加载时剥离 UTF-8 BOM；外部修改每 800ms 轮询并热加载。
- `%AppData%\lumen\state.json`：最近工作区列表（最多 10 个）。
- `Folder picker`：`pickFolderAsync` 在后台 goroutine 调用 `SHBrowseForFolderW`，选中的路径经
  `folderCh` 回到 Gio 帧循环后执行 `openWorkspace`，不会阻塞渲染；无工作区时欢迎页、
  header 工作区按钮、Logo 菜单与命令面板都提供入口。`closeWorkspace` 会拒绝有未保存标签的关闭。
- 未保存标签在关闭前不会自动退出：切换工作区会拒绝（提示先保存）。

## 11. 测试策略

- `internal/*`：各协议/客户端独立单测（假 LSP/DAP 服务器、gitignore walker、
  ConPTY live 测试按环境变量门控）。
- 根包：Go 高亮 token、运行标记、位置换算、settings 解析、quality 输出解析、
  terminal ANSI 测试等。
- 端到端验证：截图脚本（`.scratch/capture.ps1`，本地工具）、真实 gopls/dlv/ConPTY
  冒烟、`-screenshot` 窗口截图、PE 子系统检查（`windowsgui`）。
