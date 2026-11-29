# Lumen

> 一束光被整形之后，只需要照亮正在发生的那一处。

Lumen 是一个**只为 Go 语言**打造的桌面 IDE：没有活动栏、没有常驻侧栏，编辑区始终占满整个宽度；文件树、命令面板、搜索、终端、问题、设置全部是**覆盖式浮层**，打开任何一个都不会让代码移动一像素。LSP、调试、运行标记、质量检测等 Go 专属能力只对 `.go` 文件启用；JSON / YAML / TOML / Markdown 等其它文件仅提供语法高亮与普通文本编辑。

本仓库是使用 **[Gio](https://gioui.org/)** 从零重写的版本；代码托管在 [github.com/flairamos/lumen](https://github.com/flairamos/lumen)。（此前基于 go-gui 的原型已移除，仅保留 `docs/index.html` 原型与 `docs/PROTOTYPE.md` 设计说明）。

![编辑器主界面](docs/assets/editor.png)

浅色主题：

![浅色主题](docs/assets/light.png)


English UI（设置 → Language → English，写入 `settings.json`）：

![English UI](docs/assets/english.png)

首次启动的欢迎页（Gopher 标志、最近工作区与常用入口）：

![欢迎页](docs/assets/welcome.png)

---

## 功能

| 模块 | 能力 |
|---|---|
| 字体与图标 | 内置 `Outfit`（界面）与 `JetBrains Mono`（代码）字体，离线可用，CJK 自动回退系统字体；品牌标志是手绘的 **Go Gopher**（青色头像 + 标志性门牙），同时用于标题栏、欢迎页、关于卡片、任务栏/Alt+Tab 与 `lumen.exe` 文件图标（`rsrc_windows_*.syso` 内嵌） |
| Go 专属边界 | `.go` / `go.mod` / `go.sum` 才进入 gopls 同步与 Go 操作；格式化、定义、悬停、重命名、引用、代码操作、文件符号、调试、断点、运行标记、`go vet` 全部只接受 Go 源文件，其它文件会得到「仅支持 Go 文件」的明确提示；JSON/YAML/TOML/Markdown 只保留高亮 |
| 工具与路径 | 所有 Go 工具统一安装到 **GOBIN**（未设置时用 `GOPATH/bin`）；模块缓存与 Lumen 状态/缓存统一放在 **GOPATH**（状态文件为 `<GOPATH>/lumen/state.json`）；设置与关于面板直接展示 GOBIN/GOPATH/状态目录并可一键打开 |
| 自动下载 | 启动检测到缺少 gopls / dlv / staticcheck / rg 时，默认**自动下载安装**（`go install` 或 ripgrep 便携版），卡片实时显示「正在安装…」、状态栏与浮层反馈；安装完成后自动关闭卡片并提示结果；失败保留手动安装/选择程序入口。可在设置中关闭 `autoInstallTools` |
| 应用外壳 | 无边框窗口：52px 光轴同时充当标题栏（品牌 / 工作区 / 居中命令光束 / 文件树、问题、Git、设置、缩小、放大、关闭同一行），38px 药丸标签行，28px 光带状态栏；顶部无系统标题栏留白，空白区域可拖动窗口；点击左侧 logo 打开应用菜单，点击工作区名打开文件树浮层；深色与浅色主题、强调色可配置 |
| 工作区浮层 | 点击工作区名或应用菜单「工作区文件」打开覆盖式文件树：文件总数、类型图标、目录展开/折叠、当前文件高亮、未保存圆点；顶部 `＋文件` / `＋目录` 新建，右键文件或目录弹出「新建文件 / 新建文件夹 / 重命名 / 删除」，删除前确认，重命名会同步已打开标签与 LSP 文档路径；选中文件后自动收起，编辑器位置不移动 |
| 代码编辑器 | 语法高亮（Go 由 `go/scanner` 精确分词；JSON/YAML/TOML/Markdown 行式分词）、行号、当前行标记、光标/选区/滚动/撤销（gvcode）、软 Tab、括号引号自动闭合、gutter 运行标记 ▶、断点 ●、F12 跳转定义、代码块折叠（gutter 箭头或 `Ctrl+Shift+[` / `Ctrl+Shift+]`）；文件内查找/替换（`Ctrl+F` / `Ctrl+H`，支持大小写/全字/正则与 `$1` 分组替换）、转到行（`Ctrl+G`）、gopls 诊断波浪线与 F8 问题导航；选中单词只高亮选区本身，不会高亮全文其他出现处；输入 `fmt.Println` 等标准库选择器时自动补 import，未解析的第三方包/同名包在包名前显示 GoLand 风格的黄色灯泡，点击后用轻量弹窗选择模块路径；未使用的 import 在包名上绘制删除线；标签过多时标签行可横向滚动；超过 4000 行 / 512KB 或单行过长的文件使用虚拟滚动只读视图：行索引在后台流式建立，打开 100MB 级文件不阻塞窗口；只读取可见行，显示行和 256KB 数据块都有上限缓存，滚动时不会反复解码、常驻内存不随文件线性膨胀；右侧自定义滚动条可直接拖动跳转 |
| 工作区 | 首次启动不自动打开 CWD，欢迎页提供「打开文件夹」；Logo 菜单 / 命令面板 / 工作区浮层均支持打开、切换、关闭工作区；文件树、最近工作区、路径直接打开、`settings.json` 即配置；工作区文件枚举在后台执行，大仓库不阻塞首帧 |
| 命令面板 | F1 / `Ctrl+Shift+P` 唤起，命令 + 文件过滤，↑↓ 选择、Enter 执行（执行后自动收起） |
| 跨文件搜索 | ripgrep → `git ls-files` → 内置 `.gitignore` 解析三级引擎；输入去抖 + 后台执行，结果显示命中行，Enter 打开首个结果 |
| 终端 | 内置 ConPTY 真 PTY：`cmd.exe` 行式命令、运行中点 ▶/测试标记直接执行（自动保存）、输入历史、滚动、ANSI 颜色、CJK 双宽、长行折行；命令行按原始命令行传给 cmd.exe（带引号的命令不再被二次转义）；退出码/退出状态如实显示；工作区切换后输入命令使用新目录；输出可用鼠标拖选，Ctrl+C 复制选中内容，状态栏「复制输出」或 Ctrl+Shift+C 一键复制全部输出。底部抽屉（问题/源代码管理/终端/调试）共用同一高度，拖动上沿的把手即可自由缩放，且不会挡住上方代码区的操作 |
| LSP | 首次打开 Go 文件时按需启动 `gopls`（关闭最后一个 Go 标签后自动停止，避免常驻数百 MB）：实时诊断（header 计数、代码波浪线与问题抽屉）、输入时自动补全（↑↓ 选择，Enter/Tab 确认，Ctrl+Space 手动触发）、保存时格式化（可关）、F12 定义跳转、F2 重命名、Shift+F12 引用、Ctrl+. Quick Fix、Ctrl+F12 文件符号、Alt+H 悬停卡片；启动前通知排队、诊断按版本失效、请求异步执行不阻塞输入；增量文档同步 |
| 源代码管理 | 高页面双栏：左侧本地/远程分支（本地分支可点击切换），右侧冲突/已暂存/未暂存分组、逐个暂存/取消、差异查看（每行 `≡`）、提交主题与说明、提交/提交并推送，顶部获取/拉取/推送；`git status -z` 解析，中文/空格路径与重命名均正确；保存文件后自动刷新；差异在后台读取，二进制与超大文件给出明确提示 |
| 调试 | Delve DAP 图形化调试：F9 断点、F5 启动/继续、Shift+F5 停止、F10/F11/Shift+F11 步进、调用栈、变量面板、停止行标记；断点本地立即生效并后台同步，Delve 拒绝的断点显示为空心圆并在面板警告；调用栈与变量独立滚动、失败自动重试 |
| 质量检测 | Ctrl+Shift+Q 运行 `go vet` + `staticcheck`（若已安装），结果并入问题抽屉；可在保存时自动执行；工具缺失时给出明确错误而不是“通过” |
| 关于 Lumen | 应用菜单 / 命令面板打开 About 卡片：Gopher 标志、版本、Go 运行时、构建方式、平台、GOBIN / GOPATH / 状态目录（可直接打开）与仓库链接 |
| 设置 | 设置面板与 `settings.json` 双向同步：主题/强调色/字号/Tab 宽度/自动换行/行号/保存时格式化/保存时质量检测/自动安装工具即时生效；外部编辑文件会自动重新加载；写盘原子化，解析失败的 settings.json 不会被覆盖 |
| 交互反馈 | 每次状态变化在底部弹出短暂的 Toast（带淡入淡出）；安装、搜索、质量检测、Git、gopls 启动等后台任务在状态栏显示动态忙碌标签与顶部进度线；按钮有 hover/按下反馈，空状态有图标与可执行动作 |
| 欢迎页 / 快捷键 | 欢迎页展示 Gopher、产品定位、主操作按钮、最近工作区与快捷键提示；快捷键面板按「文件与编辑 / Go 导航 / 视图与面板 / 调试」分组，内容与当前实现一致 |
| 界面语言 | 中文 / English 双语，设置面板切换即时生效并写入 `settings.json` 的 `language` 字段 |
| 多显示器 / 高 DPI | 启动时按鼠标所在显示器的工作区调整窗口（不同缩放比例也适配），对齐 Windows 高 DPI 物理像素 |


更多界面：

| 工作区文件树 | 命令面板 |
|---|---|
| ![文件树](docs/assets/tree.png) | ![命令面板](docs/assets/palette.png) |

| 跨文件搜索 | 内置终端 |
|---|---|
| ![搜索](docs/assets/search.png) | ![终端](docs/assets/terminal.png) |

| 图形化调试 | LSP 悬停 |
|---|---|
| ![调试](docs/assets/debug.png) | ![悬停](docs/assets/hover.png) |

| 设置面板 | 工作区菜单 |
|---|---|
| ![设置](docs/assets/settings.png) | ![工作区](docs/assets/workspace.png) |

| 快捷键（分组） | 关于 Lumen |
|---|---|
| ![快捷键](docs/assets/keys.png) | ![关于](docs/assets/about.png) |

| Logo 菜单 | 中文注释与全角标点 |
|---|---|
| ![Logo 菜单](docs/assets/menu.png) | ![中文渲染](docs/assets/chinese.png) |

---

## 快速开始

需要 Windows 10/11 与 Go 1.27+。

```powershell
# 构建 GUI 版本（无额外控制台窗口）
.\scripts\build.ps1

# 启动（显示欢迎页，不会自动把当前目录当作工作区）
.\lumen.exe

# 指定工作区
.\lumen.exe -root D:\code\my-project

# 启动即打开某文件 / 某个浮层（便于截图与快速进入状态）
.\lumen.exe -root .\examples\hello-go -open main.go
.\lumen.exe -root .\examples\hello-go -panel debug -brk 9
```

- 首次运行会在工作区根目录生成 `settings.json`（见下）。工作区最近列表与窗口状态保存在 `<GOPATH>/lumen/state.json`（首次升级会自动迁移旧的 `%AppData%\lumen\state.json`）。

启动时会自动检查 `go`、`gopls`、`dlv`、`staticcheck`、`rg` 是否可用（也会尊重 `settings.json` 中配置的绝对路径）。检测在后台执行，并会依次搜索 GOBIN、`GOPATH/bin`、PATH 与常见安装目录；**同一套解析也供 gopls / dlv / staticcheck / rg 的实际启动使用**，因此不会再出现“面板显示已安装、LSP 却启动失败”。默认会自动下载缺失项：Go 工具执行 `go install`（统一写入 GOBIN），`rg` 下载 Windows 便携版并释放到 GOBIN；安装期间工具卡片、状态栏忙碌标签和 Toast 同步反馈，完成后卡片自动收起。可在设置里关闭「自动安装缺失工具」，也可把 `checkTools` 设为 `false` 完全跳过检测。设置面板的「工具」区会列出每个工具的当前版本：缺失显示「安装」、落后于最新版显示「更新」、已是最新显示「已安装」，并可在设置里单独「检测更新」；版本信息来自 Go module proxy / GitHub，网络不可用时只显示已安装状态。命令面板的「检查开发环境」可随时重新打开该卡片。未安装时对应功能会优雅降级（LSP 显示未启动，调试/质量检测给出错误提示）。

## 快捷键

| 操作 | 快捷键 |
|---|---|
| 命令面板 / 快速打开 | `F1` / `Ctrl+P` / `Ctrl+Shift+P` |
| 打开文件夹 / 切换工作区 | `Ctrl+O` / `Ctrl+Shift+O` |
| 工作区文件树 | `Ctrl+Shift+E` |
| 跨文件搜索 | `Ctrl+Shift+F` |
| 文件内查找 / 替换 / 转到行 | `Ctrl+F` / `Ctrl+H` / `Ctrl+G` |
| 下一个 / 上一个查找结果 | `F3` / `Shift+F3` |
| 下一个 / 上一个问题 | `F8` / `Shift+F8` |
| 终端 / 底部抽屉 | `Ctrl+\`` |
| 问题面板 | `Ctrl+J` / `Ctrl+Shift+J` |
| 保存 / 保存全部 / 关闭标签页 | `Ctrl+S` / `Ctrl+Alt+S` / `Ctrl+W` |
| 设置 / 键盘快捷键 | `Ctrl+,` / `Ctrl+Alt+K` |
| 格式化（gopls） | `Shift+Alt+F` |
| 折叠 / 展开所有代码块 | `Ctrl+Shift+[` / `Ctrl+Shift+]` |
| 跳转定义 / 悬停 | `F12` / `Alt+H` |
| 重命名符号 / 查找引用 | `F2` / `Shift+F12` |
| 代码操作（Quick Fix） | `Ctrl+.` |
| 文件符号列表 | `Ctrl+F12` |
| 质量检测 | `Ctrl+Shift+Q` |
| 启动/继续调试、停止 | `F5` / `Shift+F5` |
| 断点、步过、步入、步出 | `F9` / `F10` / `F11` / `Shift+F11` |
| 关闭浮层 | `Esc` |

## 配置：settings.json

```json
{
  "theme": "dark",
  "language": "zh",
  "accent": "#f0b03c",
  "fontSize": 13,
  "tabSize": 4,
  "lineNumbers": true,
  "wordWrap": false,
  "formatOnSave": true,
  "qualityOnSave": false,
  "checkTools": true,
  "autoInstallTools": true,
  "goplsPath": "",
  "dlvPath": "",
  "staticcheckPath": "",
  "ripgrepPath": "",
  "terminalShell": "cmd.exe",
  "debugArgs": [],
  "debugEnv": {}
}
```

- 面板与文件双向同步：面板改动会立即写回文件（原子写入），外部编辑保存后编辑器会在约 1 秒内重新加载。
- `language` 取 `zh`（默认）或 `en`，设置面板中的「语言 / Language」可即时切换。
- 当前打开的文件被外部修改时，只要没有未保存改动也会自动重新加载。
- 最近文件列表同样记录在 `settings.json` 的 `recentFiles` 中。
- `debugArgs` / `debugEnv` 传给被调试程序（Delve launch 请求）；省略即无参数、继承环境。
- `goplsPath` / `dlvPath` / `staticcheckPath` / `ripgrepPath` 可留空，程序会自动探测。
- `autoInstallTools` 默认 `true`：启动时发现缺少 gopls/dlv/staticcheck/rg 会自动下载到 GOBIN；设为 `false` 则只提示、不自动安装。
- 无效的 `accent`、字号、Tab 宽度与空 `terminalShell` 会被自动修正；**无法解析的 settings.json 不会被覆盖**，状态栏会提示解析失败。


## 架构

Gio 的即时模式 UI、gvcode 代码编辑器与一组独立服务包：

- `main.go` / `app.go`：窗口、事件循环、快捷键、主题与浮层状态
- `view_shell.go` / `view_status.go`：光轴、标签行、光带、输入框与图标
- `view_overlays.go`：文件树、命令面板、搜索、设置、快捷键、工作区、底部抽屉与空状态
- `view_editor.go` / `lexer.go` / `lexers_extra.go`：编辑器接入、Go/JSON/YAML/TOML/Markdown 高亮、gutter、折叠行号换算
- `logo.go` / `assets/icon.*` / `rsrc_windows_*.syso`：Gopher 标志的矢量绘制与 Windows 图标资源
- `find.go`：文件内查找/替换/转到行
- `editor_lsp.go` / `lsp_service.go` / `lsp_actions.go` / `completion_lsp.go` / `hover_ui.go`：gopls 生命周期、异步请求、补全与结果浮层
- `golang.go`：Go-only 边界（`isGoSource` / `isGoDocument` / `requireGoTab`）
- `terminal.go` / `ansi.go` / `internal/conpty`：ConPTY 终端、宽字符与最小 ANSI/VT 屏幕模型
- `debug_ui.go` / `debug_service.go` / `internal/dap`：Delve DAP 调试控制器与调试面板
- `quality.go`：`go vet` / `staticcheck` 后台运行与问题解析
- `git_*.go`：Git 状态解析（`-z`）、动作、差异视图与源代码管理面板
- `tool_setup.go` / `tools_paths.go` / `goenv.go`：开发工具检测、自动安装、GOBIN/GOPATH 解析与状态目录
- `feedback.go` / `shell_windows.go`：Toast、忙碌指示、进度线与系统「打开」动作
- `internal/lsp`、`internal/dap`、`internal/conpty`、`internal/searchfiles`：协议与平台客户端（均有单元测试）

详见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)。原型设计见 [docs/PROTOTYPE.md](docs/PROTOTYPE.md) 与 [docs/index.html](docs/index.html)。

## 测试

```powershell
# 一条命令跑完：gofmt / vet / test / staticcheck / gosec / govulncheck / 构建
.\scripts\checks.ps1

# 或者手动执行
$env:GOOS = "windows"
go vet ./...
go test ./... -count=1

# 需要真实工具链 / PTY 的集成测试按需开启
$env:LUMEN_LIVE = "1"; go test ./internal/conpty -count=1
$env:LUMEN_DEBUG_LIVE = "1"; go test . -run TestDebugControllerLiveSession -count=1
```

真实工具链验证路径：gopls 诊断/格式化/悬停、dlv 断点命中与调用栈、ConPTY 命令执行、ripgrep/git 搜索与内置 gitignore walker。

## 已知限制

- 终端是**行式**交互：支持运行命令、输入历史、ANSI 颜色、CJK 双宽与长行折行，但不是完整 VT 仿真（无滚动区域/全屏备用缓冲区），不适合 vim/less 这类全屏 TUI；需要全屏程序时请用系统终端。
- 其它语言只提供语法高亮（JSON/YAML/TOML/Markdown）与普通编辑：不会启动 LSP、格式化、调试或质量检测；纯文本文件不高亮。
- 浮层统一使用半透明遮罩 + 不透明卡片，不抓屏、不做背景模糊，减少内存与首帧卡顿（Gio 无 CSS `backdrop-filter`）。
- 暂未实现多光标、缩略图、调试表达式求值与断点条件；代码折叠当前为只读块折叠（展开后恢复编辑）。
- Git 冲突只提供分组与通用差异文本，没有三方合并编辑器；未跟踪目录以提示代替逐文件展开；状态最多显示 500 项。
- 自动安装需要网络与可用的 Go 工具链；`go` 本身无法由 Lumen 下载，缺失时卡片会提示先安装 Go。
- 仓库内 `third_party/gvcode` 是针对上游 gvcode v0.8.2 的最小本地 fork（`WithOccurrenceHighlight` 同时关闭光标单词与选区的全文出现处高亮），通过 `go.mod` 的 `replace` 使用。
- 仅面向 Windows（ConPTY、DAP 进程隐藏、窗口适配、Win32 资源均为 Windows 实现）。

## 图标与资源

- `assets/icon.ico` / `assets/icon.png` 是 Gopher 标志的位图版本；Go 矢量版本在 `logo.go`（标题栏、欢迎页、关于卡片）。
- `scripts/gen-icon.py` 可从零重新生成位图（需要 Pillow）。
- `rsrc_windows_amd64.syso` / `rsrc_windows_arm64.syso` 让资源管理器与任务栏直接显示 Gopher；`scripts/build.ps1`
  会在图标比 syso 新时自动调用 `go-winres` 重新生成，并在构建后刷新 Explorer 图标缓存。若固定到任务栏的旧快捷方式仍显示旧图标，请取消固定后重新固定。

```powershell
go install github.com/tc-hib/go-winres@latest
go-winres simply --arch amd64,arm64 --manifest none --icon assets/icon.ico `
  --product-name Lumen --product-version 1.1.0 --file-version 1.1.0 `
  --file-description "Lumen - Go IDE" --copyright "Copyright 2026 Lumen"
go build -trimpath -ldflags "-H windowsgui" -o lumen.exe .
```
