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
main.go                     仅解析命令行参数
internal/app/               工作台与全部产品代码
  app.go                    App 状态、事件循环、整体布局、后台任务队列
  design.go                 尺寸/圆角/字号令牌、渐变与岛屿阴影、文件类型着色、Toast 语义色
  icons.go                  16 网格图标引擎（44 个图标 + 文件类型彩色徽标）、菜单图标映射
  layout_responsive.go      响应式断点、紧凑浮层抽屉宽度/矩形、分屏轴向、面板高度预算
  view_shell.go             岛屿头部（渐变环品牌/工作区胶囊/命令光束）、胶囊标签页（徽标/新建/截断）
  view_workbench.go         Activity Bar / Sidebar（含紧凑浮层抽屉）/ Editor / 底部面板 / 面包屑 Go 操作
  view_editor.go            编辑器区域、分屏、标签页切换、响应式欢迎页
  view_overlays.go          浮层遮罩、卡片定位与 overlayStack 绘制入口
  overlay_stack.go          单一有序浮层表（绘制 / Esc / closeAll / modal）
  view_status.go            状态栏内容
  commands.go               命令注册表、快捷键解析/分发
  theme.go / fonts.go       设计令牌 → material.Theme + gvcode ColorScheme；内置字体
  widgets.go / menu.go      uiLabel 对齐契约、共享 clickable、countPill、Logo 菜单卡片
  files.go                  标签页、文件读写、文件树、异步工作区扫描
  folding.go / find.go      代码折叠、查找替换（字节级匹配）
  autoimport.go / import_picker.go / import_badge.go
                            自动 import、导入选择器、灯泡徽标
  goparse_cache.go          单文本共享 Go AST 解析缓存
  coords.go                 显示行 ↔ 源码行、rune ↔ 字节坐标
  lexer.go / lexers_extra.go Go/JSON/YAML/TOML/Markdown 语法高亮
  lsp_service.go / completion_lsp.go / editor_lsp.go / lsp_actions.go
  hover_ui.go / signature.go gopls 服务层、补全、悬停、签名、代码操作
  debug_service.go / debug_ui.go
                            Delve DAP 接入、调试面板与断点 UI
  git_*.go / merge_*.go / save_conflict.go
                            Git 状态、动作、diff、三栏合并、保存冲突
  git_housekeeping.go       .git/info/exclude、临时文件清理、settings.json 忽略
  terminal.go / terminal_vt.go / ansi.go / terminal_tabs.go
                            ConPTY、vt10x 全屏 VT、滚动回看与终端标签页
  workspace_*.go            工作区切换、文件树操作、gitignore、会话恢复
  drafts.go                 崩溃草稿
  largefile.go / largeview.go
                            大文件虚拟只读视图
  assets/                   图标与内置字体（go:embed）
internal/lsp                 LSP JSON-RPC 客户端
internal/dap                 DAP 客户端
internal/conpty              Windows ConPTY（kill-on-close Job Object）
internal/searchfiles         ripgrep / git ls-files / gitignore（支持取消）
third_party/gvcode           gvcode v0.8.2 最小本地 fork
rsrc_windows_*.syso          Windows 图标资源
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

根布局是一个 `layout.Stack`，画布为 `BgDeep → CanvasEnd` 垂直渐变：

1. 工作台列（Islands）：标题栏 48dp → 透明活动轨 52dp + 侧栏圆角卡片（右缘 6dp 间隙）+
   编辑器圆角卡片（标签页 38dp → 面包屑 30dp → 编辑器 → 底部面板，均在卡片内并被圆角裁切）
   → 透明状态栏 28dp。侧栏/编辑器卡片由 `island()` 绘制（双层环境阴影 + 描边 + 深色顶部高光），
   底部面板是主布局的一部分，不是浮层。
2. 响应式档位（`layout_responsive.go`）：`< 820dp` 为紧凑布局，工作台主体改为
   `Stack`：底层「活动栏 + 编辑列」，上层为侧栏浮层抽屉（遮罩从抽屉右侧开始，
   活动栏始终可点）；头部去掉命令光束改为搜索图标按钮；状态栏、面包屑、标签名截断、
   分屏轴向（强制纵向堆叠）与底部面板高度预算同步收缩。`≥ 1080dp` 显示头部工作区
   芯片与欢迎页双栏。`a.layoutCompact` 记录最近一帧档位，打开文件后据此收起浮层侧栏。
3. 浮层：命令面板、设置、快捷键、查找、差异等模态卡片叠加全屏点击遮罩；卡片使用
   `op.Offset` 绝对定位，不参与主列布局，因此打开/关闭不会移动编辑器。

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

`internal/app/theme.go` 定义 `UI`（背景/表面/文字/强调色/语义色）和 `Syntax`（关键字、字符串、
注释、函数、类型、内建标识符、包名……）。深色语义色与编辑器色板对齐 GoLand 的 **Dark**
方案（橙色关键字、绿色字符串、蓝色包名）；浅色对齐 **IntelliJ Light**（蓝色关键字、
绿色字符串），浅色下还会压暗注释色与用户强调色，保证 4.5:1 对比度。

`newUI(dark, accent)` 返回 UI 与 Syntax；`newMaterialTheme()` 用同一组令牌生成 material
调色板，`colorScheme()` 把 Syntax 转成 gvcode 的 `syntax.ColorScheme`。`applyTheme()` 在
主题/强调色/字体变化时重建两者，并让已打开的编辑器重新取色。

当前配色为原创 Aurora 方案：深色 *Midnight Aurora*（蓝墨画布、柔光表面、青绿 `#5fd9c8`
与长春花蓝 `#8ea2ff`、低饱和粉彩语法色）与浅色 *Porcelain Mist*（雾面画布、白色岛屿、
深青/靛蓝强调、斜体注释）。`newUI` 派生 `AccentSoft/AccentLine/AccentGlow/FocusRing/Hover/
GradFrom/GradTo/GradHover*/OnAccent/CurrentLine/Shadow`（显式不透明混色，避免 Gio 线性空间下
低 alpha 发灰；`OnAccent` 按强调色亮度自动取深墨或白色，并保证渐变两端 ≥ 4.5:1）。
旧默认琥珀 `#f0b03c` 在 `loadSettings` 中迁移为青绿默认。

`design.go` 定义圆角/高度/字号令牌、`fillGradient*`/`fillGlow`/`island` 绘制助手、
`fileIconTint` 与 `statusToneOf`；`icons.go` 是统一的 16 网格图标引擎（`iconCanvas` 精确
居中、`iconPen` 提供圆头端点、`drawFileBadge` 绘制颜色瓷片式文件徽标）。`widgets.go` 的
`uiLabel` 在布局前清除 `Min.Y` 并按自然字形盒绘制，使固定行高 Flex 中的文字、图标和胶囊
共享同一水平中线（`alignment_test.go` 锁定该契约）。完整色表、对比度与断点见
`docs/REDESIGN.md`。

字体通过 `internal/app/fonts.go` 以 `go:embed` 内置 `internal/app/assets/fonts/`：界面用 Outfit（300–700），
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
- Go 高亮：`internal/app/lexer.go` 的 `analyzeGoSource` 用一次 `go/scanner` 遍历同时产出
  byte/rune offset token（经共享扫描缓冲与 ASCII 快速路径）和扫描诊断，再传给
  `SetSyntaxTokens`（关键字/字符串/数字/注释/函数/类型/内建/运算符）；`updateTabSyntaxFast`
  同时刷新 `tab.Scan`，按键路径不再重复扫描；`runMarkers` 按行首手工解析 `func` 声明。
- `Editor.SetText` 末尾的 `SetCaret(0,0)` 在本地 fork 中走快路径，跳过 `closestToRune`
  触发的全文档 `fakeLayout`（打开 1500 行文件由约 20 ms / 35 MB 降到约 4 ms / 2.4 MB）。
- 本地 fork 的第三处补丁：gutter 的当前行高亮原先在 `gutterManager.Layout` 之后绘制，
  整条色块会盖住当前行行号；现在改为在 gutter 之前绘制，行号（当前行 86% 混色、其它行
  56% 透明度）始终清晰可见。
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
`locateInstalledBinary` 先查 GOBIN，再查 PATH 与 GOPATH 树。检测只在
设置 → 工具中手动触发（`checkTools`/`autoInstallTools` 默认关闭）；缺失的
gopls/dlv/staticcheck/rg 可一键排队安装：Go 工具走 `go install`，rg 下载官方
Windows 便携版并释放 `rg.exe`，安装结果通过 channel 回到 UI。进度和失败都显示在
设置面板与状态栏，不再有启动弹窗。`go` 本身不可自动下载，设置会提示先安装 Go。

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
- `internal/app/appicon_windows.go` 把 `internal/app/assets/icon.ico` 写到临时文件后用 `LoadImageW` 载入 16/32px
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
- 根包：Go 高亮 token、单次扫描/手工 runMarkers 语义、运行标记、位置换算、settings 解析、
  quality 输出解析、terminal ANSI 测试、响应式断点与紧凑浮层抽屉交互（`redesign_test.go`）、
  搜索行缓存失效、欢迎页多尺寸冒烟；文字/图标光学中心、16 网格居中、全部图标渲染冒烟、
  Aurora 默认色与渐变对比度、旧强调色迁移（`alignment_test.go`）。
- 基准（`bench_test.go`）：按键同步路径、单次 Go 分析（ASCII/CJK）、打开 1500 行文件、
  搜索行缓存、1440×900 整帧布局。
- 端到端验证：截图脚本（`.scratch/capture.ps1`，本地工具）、真实 gopls/dlv/ConPTY
  冒烟、`-screenshot` 窗口截图、PE 子系统检查（`windowsgui`）。
