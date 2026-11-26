# Lumen

> 一束光被整形之后，只需要照亮正在发生的那一处。

Lumen 是一个面向核心功能的 Go 桌面代码编辑器：没有活动栏、没有常驻侧栏，编辑区始终占满整个宽度；文件树、命令面板、搜索、终端、问题、设置全部是**覆盖式浮层**，打开任何一个都不会让代码移动一像素。

本仓库是使用 **[Gio](https://gioui.org/)** 从零重写的版本；代码托管在 [github.com/flairamos/lumen](https://github.com/flairamos/lumen)。（此前基于 go-gui 的原型已移除，仅保留 `docs/index.html` 原型与 `docs/PROTOTYPE.md` 设计说明）。

![编辑器主界面](docs/assets/editor.png)

浅色主题：

![浅色主题](docs/assets/light.png)

应用图标（任务栏）：

![任务栏图标](docs/assets/taskbar.png)

English UI（设置 → Language → English，写入 `settings.json`）：

![English UI](docs/assets/english.png)

---

## 功能

| 模块 | 能力 |
|---|---|
| 字体与图标 | 内置 `Outfit`（界面）与 `JetBrains Mono`（代码）字体，离线可用，CJK 自动回退系统字体；应用图标为重新设计的 Lumen 光圈菱形，打开时写入任务栏 / Alt+Tab |
| 应用外壳 | 无边框窗口：52px 光轴同时充当标题栏（品牌 / 工作区 / 居中命令光束 / 文件树、问题、Git、设置、缩小、放大、关闭同一行），38px 药丸标签行，28px 光带状态栏；顶部无系统标题栏留白，空白区域可拖动窗口；点击左侧 logo 打开应用菜单，点击工作区名打开文件树浮层；深色与浅色主题、强调色可配置 |
| 工作区浮层 | 点击工作区名或应用菜单「工作区文件」打开覆盖式文件树：文件总数、类型图标、目录展开/折叠、当前文件高亮、未保存圆点；选中文件后自动收起，编辑器位置不移动 |
| 代码编辑器 | Go 语法高亮（`go/scanner` 精确分词）、行号、当前行标记、光标/选区/滚动/撤销（gvcode）、软 Tab、括号引号自动闭合、gutter 运行标记 ▶、断点 ●、F12 跳转定义、代码块折叠（gutter 箭头或 `Ctrl+Shift+[` / `Ctrl+Shift+]`）；选中单词只高亮选区本身，不会高亮全文其他出现处 |
| 工作区 | 首次启动不自动打开 CWD，欢迎页提供「打开文件夹」；Logo 菜单 / 命令面板 / 工作区浮层均支持打开、切换、关闭工作区；文件树、最近工作区、路径直接打开、`settings.json` 即配置 |
| 命令面板 | F1 唤起，命令 + 文件模糊过滤，↑↓ 选择、Enter 执行 |
| 跨文件搜索 | ripgrep → `git ls-files` → 内置 `.gitignore` 解析三级引擎，结果显示命中行，Enter 打开首个结果 |
| 终端 | 内置 ConPTY 真 PTY：`cmd.exe` 行式命令、运行中点 ▶/测试标记直接执行、输入历史、滚动、ANSI 颜色 |
| LSP | 自动启动 `gopls`：实时诊断（header 计数与问题抽屉）、**输入时自动补全**（↑↓ 选择，Enter/Tab 确认，Ctrl+Space 手动触发）、保存时格式化（可关）、F12 定义跳转、Alt+H 悬停卡片 |
| 源代码管理 | 打开面板时自动通过 `git rev-parse` 识别工作区所属仓库、当前分支和 `git status` 工作区变更；列表点击可直接打开文件 |
| 调试 | Delve DAP 图形化调试：F9 断点、F5 启动/继续、Shift+F5 停止、F10/F11/Shift+F11 步进、调用栈、变量面板、停止行标记 |
| 质量检测 | Ctrl+Shift+Q 运行 `go vet` + `staticcheck`（若已安装），结果并入问题抽屉；可在保存时自动执行 |
| 关于 Lumen | 应用菜单 / 命令面板打开 About 卡片：版本、构建技术、平台与仓库地址 |
| 设置 | 设置面板与 `settings.json` 双向同步：主题/强调色/字号/Tab 宽度/自动换行/行号/保存时格式化/保存时质量检测即时生效；外部编辑文件会自动重新加载 |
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

| Logo 菜单 | 中文注释与全角标点 |
|---|---|
| ![Logo 菜单](docs/assets/menu.png) | ![中文渲染](docs/assets/chinese.png) |

---

## 快速开始

需要 Windows 10/11 与 Go 1.26+。

```powershell
# 构建 GUI 版本（无额外控制台窗口）
.\scripts\build.ps1

# 启动，默认打开当前目录作为工作区
.\lumen.exe

# 指定工作区
.\lumen.exe -root D:\code\my-project

# 启动即打开某文件 / 某个浮层（便于截图与快速进入状态）
.\lumen.exe -root .\examples\hello-go -open main.go
.\lumen.exe -root .\examples\hello-go -panel debug -brk 9
```

首次运行会在工作区根目录生成 `settings.json`（见下）。工作区最近列表与窗口状态保存在 `%AppData%\lumen\state.json`。

`gopls`、`dlv`、`staticcheck` 可按 PATH 自动探测，也可在 `settings.json` 中写绝对路径；未安装时对应功能会优雅降级（LSP 显示未启动，调试/质量检测给出错误提示）。

## 快捷键

| 操作 | 快捷键 |
|---|---|
| 命令面板 | `F1` / `Ctrl+Shift+P` |
| 打开文件夹 / 切换工作区 | `Ctrl+O` / `Ctrl+Shift+O` |
| 工作区文件树 | `Ctrl+Shift+E` |
| 跨文件搜索 | `Ctrl+Shift+F` |
| 终端 / 底部抽屉 | `Ctrl+\`` |
| 问题面板 | `Ctrl+Shift+J` |
| 保存 / 关闭标签页 | `Ctrl+S` / `Ctrl+W` |
| 设置 / 键盘快捷键 | `Ctrl+,` / `Ctrl+Alt+K` |
| 格式化（gopls） | `Shift+Alt+F` |
| 折叠 / 展开所有代码块 | `Ctrl+Shift+[` / `Ctrl+Shift+]` |
| 跳转定义 / 悬停 | `F12` / `Alt+H` |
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
  "goplsPath": "",
  "dlvPath": "",
  "staticcheckPath": "",
  "ripgrepPath": "",
  "terminalShell": "cmd.exe"
}
```

- 面板与文件双向同步：面板改动会立即写回文件，外部编辑保存后编辑器会在约 1 秒内重新加载。
- `language` 取 `zh`（默认）或 `en`，设置面板中的「语言 / Language」可即时切换。
- 当前打开的文件被外部修改时，只要没有未保存改动也会自动重新加载。
- 最近文件列表同样记录在 `settings.json` 的 `recentFiles` 中。

## 架构

Gio 的即时模式 UI、gvcode 代码编辑器与一组独立服务包：

- `main.go` / `app.go`：窗口、事件循环、快捷键、主题与浮层状态
- `view_shell.go` / `view_status.go`：光轴、标签行、光带、输入框与图标
- `view_overlays.go`：文件树、命令面板、搜索、设置、快捷键、工作区、底部抽屉
- `view_editor.go` / `lexer.go` / `editor_lsp.go`：编辑器接入、Go 高亮、gutter、LSP 联动
- `terminal.go` / `ansi.go`：ConPTY 终端与最小 ANSI/VT 屏幕模型
- `debug_ui.go` / `debug_service.go`：Delve DAP 调试控制器与调试面板
- `quality.go`：`go vet` / `staticcheck` 运行与问题解析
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

- 终端是**行式**交互：支持运行命令、输入历史、ANSI 颜色和滚动，但不是完整 VT 仿真，不适合 vim/less 这类全屏 TUI；需要全屏程序时请用系统终端。
- 补全已接入 gopls（仅 Go 文件）；F12 定义、Alt+H 悬停、实时诊断、格式化可用。
- 浮层统一使用半透明遮罩 + 不透明卡片，不抓屏、不做背景模糊，减少内存与首帧卡顿（Gio 无 CSS `backdrop-filter`）。
- 暂未实现多光标、缩略图；代码折叠当前为只读块折叠（展开后恢复编辑）；LSP 使用全文同步而非增量同步。
- 仓库内 `third_party/gvcode` 是针对上游 gvcode v0.8.2 的最小本地 fork（新增 `WithOccurrenceHighlight` 开关并修正部分坐标注释），通过 `go.mod` 的 `replace` 使用。
- 仅面向 Windows（ConPTY、DAP 进程隐藏、窗口适配、截图均为 Windows 实现）。
