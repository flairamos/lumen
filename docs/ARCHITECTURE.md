# Lumen 架构（Gio 版）

本文描述 Gio 重写版的分层、事件模型、关键包与约束。原型与视觉规范见
[PROTOTYPE.md](PROTOTYPE.md) 和 [index.html](index.html)。

## 1. 技术栈

| 层 | 选择 |
|---|---|
| 窗口 / 渲染 / 输入 | [Gio](https://gioui.org/) v0.10（Direct3D 11 on Windows，即时模式） |
| 代码编辑器组件 | [gvcode](https://github.com/oligo/gvcode) v0.8（文本缓冲、选区、滚动、gutter、语法 token、装饰）；仓库内 `third_party/gvcode` 为最小 fork，新增 `WithOccurrenceHighlight(false)` 用于关闭光标单词/选区的全部出现处高亮（只保留选区本身） |
| 语法高亮 | 标准库 `go/scanner` + gvcode `syntax.ColorScheme`；JSON/YAML/TOML/Markdown 由 `lexers_extra.go` 行式分词 |
| LSP | 自研 `internal/lsp`（JSON-RPC + Content-Length，gopls） |
| 调试 | 自研 `internal/dap`（Delve DAP） |
| 终端 | 自研 `internal/conpty`（Windows ConPTY）+ `ansi.go` 最小 VT 模型 |
| 搜索 | 自研 `internal/searchfiles`（ripgrep / git ls-files / 内置 gitignore） |
| 配置 | `settings.json`（工作区级）+ `%AppData%\lumen\state.json`（最近工作区） |

## 2. 目录结构

```
main.go              命令行参数、窗口创建、DPI 感知、挂起诊断看门狗
app.go               App 状态、事件循环、快捷键、整体布局（Stack 分层）
theme.go             设计令牌（UI + Syntax）→ material.Theme + gvcode ColorScheme
logo.go              Gopher 标志的矢量绘制（标题栏 / 欢迎页 / 关于 / 应用图标同源）
feedback.go          Toast、忙碌标签、状态栏进度线
golang.go            Go-only 边界（isGoSource / isGoDocument / requireGoTab）
goenv.go             GOBIN/GOPATH 解析、状态目录、子进程 Go 环境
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
files.go             标签页、文件读写、文件树、命令面板模型、问题聚合、异步工作区扫描
find.go              文件内查找/替换/转到行（浮层、匹配高亮、正则与整词）
editor_lsp.go        gopls 生命周期与编辑器联动（诊断/格式化/定义/异步请求）
lsp_service.go       gopls 服务层（由 internal/lsp 封装；启动前通知队列、版本化诊断）
lsp_actions.go       重命名、引用、代码操作、文件符号与通用结果选择器
completion_lsp.go    gopls 补全桥接（非阻塞请求 + 本地过滤）
lexers_extra.go      JSON/YAML/TOML/Markdown 行式语法高亮
tool_setup.go        开发工具检测/自动安装/版本检查与开发环境卡片
tools_paths.go       统一的工具路径解析缓存（gopls/dlv/staticcheck/rg）
shell_windows.go     ShellExecute 风格“打开文件/文件夹/链接”（设置与关于）
shell_other.go       非 Windows 的空实现（保持测试可编译）
git_diff.go          统一差异视图（异步读取、二进制/未跟踪预览、自动换行）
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
     排空后台通道：UI 回调 → 质量检测 → 搜索结果 → 诊断 → 工具检测 → 工作区扫描
     应用焦点请求 → 快捷键 → 浮层按键 → 轮询外部文件变更
     layout(gtx)            // 绘制一帧
     e.Frame(gtx.Ops)
}
```

后台工作（LSP 请求、git diff、质量检测、搜索、文件枚举、工具探测）不会直接读写
`App` 或任何 widget：它们把结果发到通道，或通过 `App.post(fn)` 排队；帧循环在 UI
goroutine 上依次执行这些闭包，再开始布局。这一约束避免了此前质量检测/搜索在后台
线程调用 `updateProblems` 或 `SetText` 造成的数据竞争。

根布局是一个 `layout.Stack`：

1. 主列：光轴 52dp → 标签行 38dp → 编辑器（Flexed）→ 光带 28dp。
2. 浮层：当任一浮层打开时叠加全屏点击遮罩 + 卡片；卡片使用 `op.Offset` 绝对定位，
   **不参与主列布局**，因此打开/关闭不会移动编辑器。底部抽屉是唯一的非模态浮层：
   只画卡片、不画全屏遮罩，卡片背景自行吞掉点击，因此终端/问题/源代码管理打开时
   上方代码区仍可点击、输入和运行；抽屉高度四页共用，拖动上沿把手调整。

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
- gutter 分三列：最左 `runGutter`（▶ 运行/测试/基准与调试暂停箭头）、`LineNumberProvider` 行号（最少 2 位宽度）、
  右侧 `marksGutter`（左半折叠箭头、右半断点圆点），最后是 `dividerGutter` 的 1px 分界线；运行、断点、
  折叠各自有独立的命中区，点击 ▶ 不会误触折叠，断点也不会压在折叠箭头上；
- Go 高亮：`lexer.go` 用 `go/scanner` 产出 byte offset → rune offset 的 token，
  再传给 `SetSyntaxTokens`（关键字/字符串/数字/注释/函数/类型/内建/运算符）；
- gutter 点击通过 `gutter.InteractiveGutter.HandleClick` 路由到 `runMarker` 或
  `toggleBreakpoint`。

`gvcode` 会为整个文档做排版以计算滚动高度，每行保留的字形切片约 25–30 KB。因此
`openFile` 先用 `inspectText` 线性扫描：超过 4000 行、512 KB 或单行 4000 字符的文件
切换到 `largeview.go` 的虚拟只读视图：`largeFile` 只保留行首索引，按 128 KB 分块读取
（8 块 LRU），`layout.List` 只请求视口内的行；滚轮/PageUp/PageDown/Home/End 直接改
List 位置，拖动按行选择并只读取选中范围到剪贴板。编辑器顶部横幅说明只读；`saveActive`/
`formatActive`/gopls/运行标记等写路径全部跳过预览标签，避免把截断内容写回原文件。

`autoimport.go` 用 `go/parser` 在每次编辑后检查 `pkg.Symbol` 选择器：内置的常用标准库
映射会自动补 import；第三方包、或同名包与标准库冲突时转交 `import_picker.go`。插入
到现有 import 块/单条 import/package 行之后，保留光标与撤销组。同一棵 AST 也用于判断
未使用 import：非 `_`/`.` 的包若没有任何选择器引用，就在别名或路径名上添加
`Strikethrough` 装饰（来源 `lumen.unusedimports`），保存/格式化后仍由下一轮编辑自动刷新。

`import_picker.go` 处理标准库无法唯一决定的情况：`go list -e all` 在后台建立包名索引
（`GOPROXY=off`，6s 超时），并补充 `go.mod` require 的根包。未解析的包名不会被自动弹
窗打断输入；`import_badge.go` 在包名末尾绘制一个 `＋`，用独立的 pointer tag 接收点击，
在紧邻位置展开一个约 310dp 的轻量弹窗，列出模块路径和「标准库/第三方」，点击后
按同一插入逻辑写入 import。索引尚未完成时弹窗先显示查找状态，完成后再刷新；弹窗可
通过 ×、Esc 或继续输入关闭。

运行标记：`runMarkers` 用正则找到 `func main`、`TestXxx`、`BenchmarkXxx`，
点击后先保存脏文件，再在终端中执行 `go run .`、`go test -v -count=1 -run ^Name$ .`
或 `go test -bench ^Name$ -run ^$ .`（基准单独分类）。

## 6. 服务层

### LSP（`lsp_service.go` + `internal/lsp`）

`StartAsync` 在后台完成 Initialize/Initialized；握手完成前到达的 didOpen/didChange
进入每文档合并队列，ready 后统一 flush，避免 gopls 在 initialize 之前收到通知而丢弃文档。
诊断通过 `textDocument/publishDiagnostics` 进入快照，UI 在 `updateProblems()` 读取；
`didOpen`/`didChange` 会清空该 URI 的旧快照，且版本号更旧的 publish 被忽略，因此不会把
上一次文本的诊断映射到编辑后的缓冲区。引用、符号、代码操作、重命名、定义、悬停与手动
格式化都在 goroutine 中请求，再通过 `App.post` 在 UI goroutine 应用；保存时格式化使用
同步的 `formatActiveSync()`，保证写盘内容已格式化。文档同步为单次编辑增量（无法表示为
单段编辑时回退为整段替换），位置换算统一处理 UTF-16 列。

### 工具路径与自动安装（`goenv.go` + `tool_setup.go` + `tools_paths.go`）

路径规则与 Go 自身一致：`GOBIN` 优先，未设置时用第一个 `GOPATH/bin`；所有
`go install` 都由 `envWithGOBIN` 把 `GOBIN`/`GOPATH` 固定到该目录，随后
`locateInstalledBinary` 先查 GOBIN，再查 PATH 与 GOPATH 树。启动检测在后台执行；
若 `autoInstallTools` 为真（默认），缺失的 gopls/dlv/staticcheck/rg 会自动排队安装：
Go 工具走 `go install`，rg 下载官方 Windows 便携版并释放 `rg.exe`，安装结果通过
channel 回到 UI。安装完成且所有可安装项就绪时工具卡片自动收起；失败保留卡片与
手动安装/选择程序入口。`go` 本身不可自动下载，卡片会明确提示先安装 Go。

`<GOPATH>/lumen/state.json` 保存最近工作区（启动时从旧的 `%AppData%\lumen` 迁移）；
`<GOPATH>/lumen` 也是后续缓存的统一位置，模块缓存仍由 Go 维护在 `GOPATH/pkg/mod`。

### Go-only 边界（`golang.go`）

`.go` 才是 Go 源文件；`go.mod`/`go.sum` 允许进入 gopls 同步，但不参与格式化/调试等
源文件操作。`requireGoTab` 在动作入口给出「仅支持 Go 文件」并返回 nil，因此格式化、
定义、悬停、重命名、引用、代码操作、文件符号、断点、调试与补全都不会向 gopls/Delve
发送非 Go 文件。运行标记与 `go vet` 扫描也只处理 `.go`；JSON/YAML/TOML/Markdown
只走 `syntaxTokensFor` 的行式高亮，完全不启动服务。

### 交互反馈（`feedback.go`）

状态字符串变化会镜像成 2.6s Toast（淡入/淡出，UI 线程绘制，不接收输入）；状态栏在
安装、搜索、质量检测、Git、gopls 启动等任务期间显示带省略号的忙碌标签，并在光带顶部
绘制进度线；空状态使用矢量图标 + 标题 + 说明 + 可执行动作；主要按钮具备 hover 与按下
反馈。所有这些都在帧循环内根据 App 状态绘制，不引入额外 goroutine 或事件类型。

### DAP（`debug_service.go` + `internal/dap`）

启动 `dlv dap --listen=127.0.0.1:<port>`（隐藏控制台），按 Delve 支持的方式把
目录/文件解析为 `debug` 模式、可执行文件为 `exec`；Initialize → Launch →
SetExceptionBreakpoints → ConfigurationDone。后台 goroutine 消费 DAP 事件，
更新 snapshot；UI 每帧读取 `Snapshot()`。每次停止递增 stop epoch，迟到的
Refresh 结果会被丢弃；调用栈/变量分别使用独立列表，作用域失败会继续并退避重试。
断点本地立即生效、后台同步，Delve 拒绝的断点以空心圆和警告条呈现。

### 终端（`terminal.go` + `internal/conpty` + `ansi.go`）

`conpty.Start(Config{CommandLine/Command, Cwd, Cols, Rows})` 创建伪终端；后台读循环把
原始字节喂给 `termScreen`（SGR/CSI/回退/清行、宽字符单元格、4000 行 scrollback）。
输入行 Enter 时：空闲则用原始命令行 `shell /d /s /c "<payload>"`（不经过 argv 的
MS-CRT 二次转义），运行中则写 PTY；Ctrl+C 仅在有进程或没有选区时拦截。长行按测得的
单元格宽度折行渲染，PTY 列数由 `CellCols` 与渲染宽度保持一致。

`terminal_selection.go` 在 `wrapRows` 坐标上维护拖选范围：指针 Press 锚定、Drag 扩展、
Release 保留，按行/单元格绘制半透明选区；Ctrl+C 优先复制选区（无选区时才中断进程），
`Ctrl+Shift+C` 与状态栏「复制输出」调用 `copyTerminalText`，通过 Gio
`clipboard.WriteCmd` 写入系统剪贴板；复制全部时按逻辑行拼接并去掉尾部空白行。

### 搜索（`internal/searchfiles`）

优先 `rg --json`，其次 `git ls-files` 候选集，最后内置 gitignore walker；
统一返回命中行/列/行文本。UI 输入去抖 120ms，由后台 worker 串行执行并只接受最新
序号的结果，因此大仓库搜索不会冻结帧。

### 质量（`quality.go`）

后台顺序执行 `go vet ./...` 与 `staticcheck ./...`（可配置路径或统一解析），解析
`path:line:col: message` 并在 UI goroutine 合并进问题列表（与 LSP 同位置去重）；
支持保存时自动执行。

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
  图标，再以 `WM_SETICON` 写入窗口，因此任务栏和 Alt+Tab 显示 Gopher 标志。
- `rsrc_windows_amd64.syso` / `rsrc_windows_arm64.syso` 由 `go-winres` 生成，内嵌同一张
  ICO 以及产品/版本信息；`go build` 会自动链接它们，因此资源管理器、开始菜单和
  `lumen.exe` 文件图标也不再是默认图标。`scripts/gen-icon.py` 负责从矢量比例重绘
  `icon.png`/`icon.ico`，改标志后需重新运行 `go-winres`。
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
