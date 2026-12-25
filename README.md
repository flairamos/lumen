# Lumen

> 一束光被整形之后，只需要照亮正在发生的那一处。

Lumen 是一个**只为 Go 语言**打造的 Windows 桌面 IDE，采用原创的 **Aurora** 视觉语言：深色 *Midnight Aurora* / 浅色 *Porcelain Mist* 两套低眩光配色、青绿—紫蓝品牌渐变与**悬浮岛屿（Islands）**布局——圆角侧栏卡片、圆角编辑卡片、透明活动轨、胶囊标签与带光晕的欢迎页；资源管理器、搜索、源代码管理、调试、多终端、命令面板与问题/测试输出都在同一个工作台里完成，同时保留焦点模式。LSP、调试、运行标记、质量检测等 Go 专属能力只对 `.go` 文件启用；JSON / YAML / TOML / Markdown 等其它文件提供语法高亮与普通文本编辑。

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
| 字体与图标 | 内置 `Outfit`（界面）与 `JetBrains Mono`（代码）字体，离线可用，CJK 自动回退系统字体；品牌标志是手绘的 **Go Gopher**（青色头像 + 标志性门牙），同时用于标题栏、欢迎页、关于卡片、任务栏/Alt+Tab 与 `lumen.exe` 文件图标（`rsrc_windows_*.syso` 内嵌）。界面使用统一的 **16 网格图标系统**（44 个线性图标：统一 1.5 线宽、圆头端点、16×16 中心精确映射），文件以**类型彩色徽标**区分（Go / JSON / YAML / Markdown / 图片 / 锁 / 文本）；`uiLabel` 保持自然文字高度并让图标与文字共享同一光学中线 |
| Go 专属边界 | `.go` / `go.mod` / `go.sum` 才进入 gopls 同步与 Go 操作；格式化、定义、悬停、重命名、引用、代码操作、文件符号、调试、断点、运行标记、`go vet` 全部只接受 Go 源文件，其它文件会得到「仅支持 Go 文件」的明确提示；JSON/YAML/TOML/Markdown 只保留高亮 |
| 工具与路径 | 所有 Go 工具统一安装到 **GOBIN**（未设置时用 `GOPATH/bin`）；模块缓存与 Lumen 状态/缓存统一放在 **GOPATH**（状态文件为 `<GOPATH>/lumen/state.json`）；设置与关于面板直接展示 GOBIN/GOPATH/状态目录并可一键打开 |
| 开发工具 | 开发环境检查集中在 **设置 → 工具**：列出 go/gopls/dlv/staticcheck/rg 的版本与状态，可重新检测、一键安装、选择程序路径；`checkTools` / `autoInstallTools` 默认关闭，启动时不再弹窗 |
| 应用外壳（Aurora Islands） | 无边框悬浮岛屿工作台：画布为 `BgDeep → CanvasEnd` 垂直渐变，**侧栏与编辑器各为 14dp 圆角岛屿卡片**（1px 描边 + 双层环境阴影 + 深色顶部玻璃高光），底部抽屉嵌在编辑卡片内；48dp 标题栏（渐变环 Gopher 品牌磁贴 / 工作区胶囊 / 居中命令光束 / 搜索与侧栏·面板开关 / 图标化窗口按钮）；活动轨为 38dp 圆角磁贴（选中强调色软底 + 描边 + 数字气泡）；胶囊标签（类型徽标、未保存圆点、圆形关闭按钮、活动渐变下划线、`+` 新建、横向滚动与拖拽重排）；面包屑 + **渐变「运行」/ 幽灵「测试」** Go 操作；28dp 透明状态栏（分支胶囊、问题胶囊、可点击行列号、语言/LSP、调试标签）；头部可拖动、Logo 菜单、标签右键菜单。深色 *Midnight Aurora* / 浅色 *Porcelain Mist* + 5 个强调色预设（旧琥珀默认自动迁移为青绿），所有文字/语法 token 与渐变两端通过 4.5:1 对比度测试。**响应式**：`< 820dp` 侧栏变浮层抽屉卡片（遮罩/关闭/选中文件后收起、首帧自动折叠），头部收敛为搜索图标，状态栏折叠次要信息，面包屑 ≤ 3 段、Go 操作仅图标，标签名上限 104dp，左右分屏强制纵向堆叠，底部面板高度预算收紧；`≥ 1080dp` 显示工作区胶囊与欢迎页双栏；`< 620dp` 矮窗进一步压缩面板 |
| 资源管理器 | 左侧 Explorer 侧栏：强调色标题条 + 文件总数徽标、**文件名筛选框**、类型着色图标、目录展开/折叠、当前文件高亮（左侧强调条）、未保存圆点；顶部新建文件/文件夹/刷新，目录图标区分展开态与 `.git` 目录；右键文件或目录弹出「新建文件 / 新建文件夹 / 重命名 / 删除 / 复制路径」，删除前确认；面包屑路径段可直接定位到资源管理器 |
| 代码编辑器 | 语法高亮（Go 由 `go/scanner` 精确分词；JSON/YAML/TOML/Markdown 行式分词）、行号、当前行标记、光标/选区/滚动/撤销（gvcode）、软 Tab、括号引号自动闭合、gutter 运行标记 ▶、断点 ●、F12 跳转定义、代码块折叠（gutter 箭头或 `Ctrl+Shift+[` / `Ctrl+Shift+]`）、标签拖拽重排、完整 Editor Group（每栏独立标签栏/活动文档，左右或上下分屏，点击编辑器切换焦点）；**面包屑右侧上下文「运行 / 测试」按钮**（仅 Go 源文件，自动保存后从模块根执行 `go run` / `go test`）；文件内查找/替换（`Ctrl+F` / `Ctrl+H`，支持大小写/全字/正则与 `$1` 分组替换）、转到行（`Ctrl+G`）、gopls 诊断波浪线与 F8 问题导航；选中单词只高亮选区本身，不会高亮全文其他出现处；输入 `fmt.Println` 等标准库选择器时自动补 import，未解析的第三方包/同名包在包名前显示 GoLand 风格的黄色灯泡，点击后用轻量弹窗选择模块路径；未使用的 import 在包名上绘制删除线；标签过多时标签行可横向滚动；超过 4000 行 / 512KB 或单行过长的文件使用虚拟滚动只读视图：行索引在后台流式建立，打开 100MB 级文件不阻塞窗口；只读取可见行，显示行和 256KB 数据块都有上限缓存，滚动时不会反复解码、常驻内存不随文件线性膨胀；右侧自定义滚动条可直接拖动跳转 |
| 重构 | **提取变量 / 提取常量**：选中 Go 表达式后按 `Ctrl+Alt+V` / `Ctrl+Alt+C`，输入名称，自动在所在行上方插入 `name := expr` / `const name = expr` 并把选区替换为名称；整个操作为单个撤销步骤；支持多行表达式自动加括号；名称做 Go 标识符校验；快捷键面板和长列表补齐滚动条 |
| 工作区 | 首次启动不自动打开 CWD，欢迎页和资源管理器空状态提供「打开文件夹」；Logo 菜单 / 命令面板支持打开、切换、关闭工作区；最近工作区、路径直接打开、`settings.json` 即配置；工作区文件枚举在后台执行，大仓库不阻塞首帧 |
| 命令面板 | F1 / `Ctrl+P` / `Ctrl+Shift+P` 唤起：**最近文件 + 工作区文件 + 命令**混合搜索，按 文件/编辑/转到/视图/Go/Git/工作区/帮助 分组，↑↓ 选择、Enter 执行（执行后自动收起） |
| 跨文件搜索 | ripgrep → `git ls-files` → 内置 `.gitignore` 解析三级引擎；输入去抖 + 后台执行；结果**按文件分组、可折叠**，支持区分大小写 / 全字匹配 / 正则（Aa / W / .*），命中行号与匹配词高亮，点击跳转；面板显示引擎与结果数；**支持跨文件替换**：替换输入框 + 全部替换，带确认、原子写入和完成后自动刷新 |
| 终端 | 内置 ConPTY **常驻交互式 shell**：每个标签页一个 shell 进程（不再每条命令新起进程），启动即出现 PowerShell 横幅与 `PS 路径>` 提示符；默认 shell 优先级 `LUMEN_SHELL` → 设置项 `terminalShell` → `powershell.exe` → `pwsh.exe` → Git Bash → `cmd.exe`，并注入 `TERM=xterm-256color` / `COLORTERM=truecolor`；**设置面板自动检测本机已安装的 shell（PowerShell / PowerShell 7 / Git Bash / cmd.exe）并可一键切换**，无需手动选路径（`更多…` 仍可指定自定义 wrapper）；**cell 网格是唯一渲染路径**（vt10x 处理普通/备用屏幕、滚动区域、光标定位、SGR 16/256 色/真彩色、粗体/斜体/下划线/反色，所有单元格背景都会填充，CJK 双宽对齐）；实心块光标在聚焦时以约 530ms 闪烁，失焦时改为空心描边光标，程序隐藏光标时消失；原始按键（方向键及其 Shift/Ctrl/Alt 变体、Ctrl 组合、F1–F12、Alt+字母、IME `EditEvent`）直通 PTY，Ctrl+C 发送 `0x03` 中断，Ctrl+Shift+C 复制网格选区（无选区时复制可见屏幕），Ctrl+Shift+V 粘贴并在 shell 请求时使用 bracketed paste，Ctrl+Shift+A 全选；标签标题优先取 OSC 标题，否则「目录名 — shell」，可右键**重命名 / 复制标题 / 在此目录新建终端 / 关闭其他 / 关闭右侧 / 重新启动**，宽度自适应并省略超长标题；`exit` 后标签保留并显示「(已退出)」，可从右键菜单重启；运行/测试等一次性命令在独立任务标签中执行，不会打断正在交互的 shell |
| LSP | 首次打开 Go 文件时按需启动 `gopls`（关闭最后一个 Go 标签后自动停止，避免常驻数百 MB）：实时诊断（状态栏/抽屉计数、代码波浪线与问题抽屉）、输入时自动补全（↑↓ 选择，Enter/Tab 确认，Ctrl+Space 手动触发）、**参数签名提示（输入 `(`/`,` 自动出现，Ctrl+Shift+Space 手动）**、保存时格式化（gopls 不可用时可回退 `gofmt`）、F12 定义跳转（多处定义弹出选择）、F2 重命名、Shift+F12 引用、Ctrl+. Quick Fix、Ctrl+F12 文件符号、**Ctrl+T 工作区符号**、Alt+H 悬停卡片；`go.mod` 外部变化时自动重启 gopls；命令面板可手动重启 gopls；启动前通知排队、诊断按版本失效、请求异步执行不阻塞输入 |
| 源代码管理 | VSCode + GitLens 风格：左侧 SCM 侧栏显示分支、变更与提交历史入口；底部「源代码管理」标签内切换「更改 / 历史」双视图。支持本地/远程分支切换、**新建/删除/合并分支**、冲突/已暂存/未暂存分组、**冲突/变更行右键菜单：查看差异、丢弃、打开三栏合并编辑器（本地/远程/结果，可整侧采用、两边保留或直接编辑结果，保存后自动 git add）、采用本地/远程、标记已解决（破坏性操作带确认）；行内只保留暂存/取消暂存单按钮**、分支右键检出/删除/重命名、冲突标记行高亮、**逐文件放弃更改（带确认）**、**Ctrl/Shift 点击多选变更行，右键批量暂存 / 取消暂存 / 丢弃**、**放弃全部已跟踪更改**（只还原工作区，已暂存内容保留）、差异查看、提交主题与说明、提交/提交并推送、获取/拉取/推送；**变更行可在面板内展开行内 diff 预览，并按 hunk 粒度暂存或丢弃**；「历史」显示**提交图谱**、短哈希、作者、相对时间和 refs，支持工作区/当前文件范围切换，点击提交在面板内查看详情与差异（需要时再「浮层打开」完整 diff）。状态栏显示当前行 blame（作者/时间/摘要，点击打开提交），命令支持文件历史、复制提交哈希、**贮藏面板（贮藏/应用/丢弃）**。**拣选/回退/合并冲突后有「继续 / 中止」收尾入口**，仓库不会卡在 sequencer 状态。`git status -z` 解析，中文/空格路径与重命名均正确；保存后自动刷新；差异在后台读取，二进制与超大文件给出明确提示 |
| 调试 | Delve DAP 图形化调试：F9 断点、F5 启动/继续、Shift+F5 停止、F10/F11/Shift+F11 步进、调用栈、**可展开变量树**、**表达式求值输入框**、**watch 监视列表**、**条件断点（Ctrl+Shift+F9）**、**调试当前包的测试**、停止行标记；断点本地立即生效并后台同步，Delve 拒绝的断点显示为空心圆并在面板警告；调用栈与变量独立滚动、失败自动重试；启动前自动保存全部文件，调试目标从模块根目录运行，项目相对配置文件可正常读取 |
| 质量检测 | Ctrl+Shift+Q 运行 `go vet` + `staticcheck`（若已安装），结果并入问题抽屉；可在保存时自动执行；工具缺失时给出明确错误而不是“通过” |
| Go 任务 | 命令面板/快捷键执行 **运行当前包、测试当前包、测试全部包、构建全部包、go generate、go mod tidy**；运行/测试前保存全部文件，并从最近的 `go.mod` 模块根目录执行，项目相对路径（configs/、migrations/）不再因工作目录错误而失败 |
| 测试 | `Ctrl+Shift+F5` 在底部 **测试** 抽屉运行 `go test -json`：按包/测试显示 ✓/✕/○/运行中、耗时和失败文件:行，失败行可直接跳转；支持运行全部测试、停止测试、清空结果；测试输出结构化，不再只能从终端滚动翻找 |
| 稳定性 | 关闭窗口时若有未保存文件先弹出「保存并退出 / 不保存退出 / 取消」；系统强制结束（Alt+F4、任务管理器、崩溃）会把未保存缓冲区写入 `<GOPATH>/lumen/drafts`，下次启动可通过命令面板**恢复/丢弃草稿**；源文件保存使用临时文件+原子重命名；`crash.log` 记录未捕获 panic 与启动错误 |
| 关于 Lumen | 应用菜单 / 命令面板打开 About 卡片：Gopher 标志、版本、Go 运行时、构建方式、平台、GOBIN / GOPATH / 状态目录（可直接打开）与仓库链接 |
| 设置 | 设置面板与 `settings.json` 双向同步，**关键字搜索设置、可直接打开 settings.json、终端 shell 可选择/恢复自动探测**；主题/强调色/字号/Tab 宽度/自动换行/行号/保存时格式化/保存时质量检测/自动安装工具即时生效；无工作区时写入用户级设置；外部编辑文件会自动重新加载；写盘原子化，解析失败的 settings.json 不会被覆盖 |
| 交互反馈 | 每次状态变化在右下角状态栏上方弹出语义化 Toast 胶囊（成功/警告/错误/信息 各自图标、柔和描边与阴影，淡入淡出）；安装、搜索、质量检测、Git、gopls 启动等后台任务在状态栏显示动态忙碌胶囊与渐变进度线；按钮/磁贴有 hover/按下/选中反馈，空状态有图标、标题、说明与胶囊动作 |
| 欢迎页 / 快捷键 | 欢迎页为响应式 Hero：宽屏两栏（左：渐变环 + 光晕 Gopher 磁贴、标题与徽章、定位语、4 枚带图标能力胶囊、渐变主按钮/幽灵次按钮、键帽快捷键条；右：最近工作区/最近文件卡片，无记录时显示带键帽的快捷键表），背景右上/左下为逐点衰减的淡点阵纹理；窄屏（`< 560dp`）自动缩小 磁贴与间距、能力胶囊 2×2、按钮纵排，单栏可滚动；快捷键面板 15sp 标题、分组强调竖条、34dp 行与键帽键位、页脚键帽提示，按「文件 / 编辑 / 转到 / 视图 / Go / Git / 工作区 / 外观 / 工具 / 调试 / 帮助」分组 |
| 性能 | 按键路径单次 `go/scanner` 同时产出高亮 token 与诊断；ASCII 源文件跳过字节→rune 索引表；扫描缓冲跨次复用（大文件不常驻）；`runMarkers` 按行首手工解析替代全文正则；诊断复用按键时的文本快照；搜索侧栏行缓存每帧零分配；本地 gvcode fork 为 `SetCaret(0,0)` 增加快路径，打开文件不再构建整篇假布局。实测按键同步路径 1.30ms → ≈0.50ms、分配 969KB → 124KB；打开 1500 行 Go 文件 20.1ms → 4.2ms、分配 35.3MB → 2.4MB（详见 `docs/REDESIGN.md` 与 `Benchmark*`） |
| 界面语言 | 中文 / English 双语，设置面板切换即时生效并写入 `settings.json` 的 `language` 字段 |
| 多显示器 / 高 DPI | 启动时按鼠标所在显示器的工作区调整窗口（不同缩放比例也适配），对齐 Windows 高 DPI 物理像素 |


完整改造方案（Aurora 设计令牌与配色表、对齐契约、图标系统、响应式断点、组件改动、性能基准与逐文件改动索引）见 **[docs/REDESIGN.md](docs/REDESIGN.md)**。

紧凑窗口（760×640）：侧栏折叠为浮层抽屉，编辑区占满宽度，头部命令光束收敛为搜索按钮：

![紧凑布局](docs/assets/compact.png)

更多界面：

| 工作区文件树 | 命令面板 |
|---|---|
| ![文件树](docs/assets/tree.png) | ![命令面板](docs/assets/palette.png) |

| 跨文件搜索 | 内置终端 |
|---|---|
| ![搜索](docs/assets/search.png) | ![终端](docs/assets/terminal.png) |

| 图形化调试 | 结构化测试 |
|---|---|
| ![调试](docs/assets/debug.png) | ![测试](docs/assets/test.png) |

| LSP 悬停 | 文件内查找 |
|---|---|
| ![悬停](docs/assets/hover.png) | ![查找](docs/assets/find.png) |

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

需要 Windows 10/11 与 Go 1.27.5+。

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

- 首次运行会在工作区根目录生成 `settings.json`（见下）。工作区最近列表、窗口尺寸/最大化状态和上次工作区/标签页保存在 `<GOPATH>/lumen/state.json`，下次启动自动恢复；`lumen.exe -fresh` 可跳过会话恢复直接进入欢迎页，关闭工作区也会清除会话记录（首次升级会自动迁移旧的 `%AppData%\lumen\state.json`）。

开发环境检查集中在 **设置 → 工具**，启动时不再自动弹窗。检测在后台执行，并会依次搜索 GOBIN、`GOPATH/bin`、PATH 与常见安装目录；**同一套解析也供 gopls / dlv / staticcheck / rg 的实际启动使用**，因此不会再出现“面板显示已安装、LSP 却启动失败”。设置里可手动「重新检测 / 一键安装」：Go 工具执行 `go install`（统一写入 GOBIN），`rg` 下载 Windows 便携版并释放到 GOBIN；安装进度写入设置面板和状态栏。每个工具的当前版本也会列出：缺失显示「安装」、落后显示「更新」、已是最新显示「已安装」。`checkTools` / `autoInstallTools` 默认关闭；命令面板的「检查开发环境」会直接打开设置。未安装时对应功能会优雅降级（LSP 显示未启动，调试/质量检测给出错误提示）。

## 快捷键

| 操作 | 快捷键 |
|---|---|
| 命令面板 / 快速打开 | `F1` / `Ctrl+P` / `Ctrl+Shift+P` |
| 打开文件 / 打开或切换工作区 | `Ctrl+O` / `Ctrl+Shift+O` |
| 工作区文件树 | `Ctrl+Shift+E` |
| 跨文件搜索 | `Ctrl+Shift+F` |
| 文件内查找 / 替换 / 转到行 | `Ctrl+F` / `Ctrl+H` / `Ctrl+G` |
| 跨文件替换 | `Ctrl+Shift+H` |
| 下一个 / 上一个查找结果 | `F3` / `Shift+F3` |
| 下一个 / 上一个问题 | `F8` / `Shift+F8` |
| 终端 / 底部抽屉 | `Ctrl+\`` |
| 问题面板 | `Ctrl+J` / `Ctrl+Shift+J` |
| 保存 / 保存全部 / 关闭标签页 | `Ctrl+S` / `Ctrl+Alt+S` / `Ctrl+W` |
| 设置 / 键盘快捷键 | `Ctrl+,` / `Ctrl+Alt+K` |
| 格式化（gopls / gofmt） | `Shift+Alt+F` |
| 工作区符号 / 函数签名 | `Ctrl+T` / `Ctrl+Shift+Space` |
| 条件断点 | `Ctrl+Shift+F9` |
| 运行当前包 / 测试当前包 / 构建全部包 | `Ctrl+F5` / `Ctrl+Shift+F5` / `Ctrl+Shift+B` |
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
  "accent": "#5fd9c8",
  "fontSize": 13,
  "tabSize": 4,
  "lineNumbers": true,
  "wordWrap": false,
  "formatOnSave": true,
  "qualityOnSave": false,
  "checkTools": false,
  "autoInstallTools": false,
  "goplsPath": "",
  "dlvPath": "",
  "staticcheckPath": "",
  "ripgrepPath": "",
  "terminalShell": "",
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
- `checkTools` / `autoInstallTools` 默认 `false`：启动时不再自动探测或安装工具；开发环境检查集中在设置 → 工具，可手动重新检测或一键安装。
- 无效的 `accent`、字号、Tab 宽度会被自动修正；空 `terminalShell` 表示自动探测 shell；**无法解析的 settings.json 不会被覆盖**，状态栏会提示解析失败。


## 架构

根目录只保留入口，其余代码按包归类：

- `main.go`：仅解析命令行参数
- `internal/app/`：工作台、编辑器接入、命令/快捷键、主题、Git、终端、调试、工具检测与所有 UI；`design.go` 集中尺寸/语义色/文件类型着色令牌，`layout_responsive.go` 负责断点与紧凑布局计算，`redesign_test.go` 覆盖响应式与性能相关行为
- `internal/app/assets/`：图标与内置字体（`go:embed`）
- `internal/lsp`、`internal/dap`、`internal/conpty`、`internal/searchfiles`：协议与平台客户端（均有单元测试）
- `third_party/gvcode`：编辑器内核的最小本地 fork（`WithOccurrenceHighlight(false)`；`TextView.SetCaret(0,0)` 快路径跳过全文档假布局）
- `rsrc_windows_*.syso`：Windows 图标资源

`internal/app` 内部继续按前缀分组：`view_*` 负责 UI、`git_*` 负责 Git、`lsp_*` / `debug_*` / `terminal_*` 负责各服务接入、`workspace_*` 负责工作区与文件树。

详见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)。早期 HTML 原型（历史资料）见 [docs/PROTOTYPE.md](docs/PROTOTYPE.md) 与 [docs/index.html](docs/index.html)。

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
$env:LUMEN_DEBUG_LIVE = "1"; go test ./internal/app -run TestDebugControllerLiveSession -count=1
```

真实工具链验证路径：gopls 诊断/格式化/悬停、dlv 断点命中与调用栈、ConPTY 命令执行、ripgrep/git 搜索与内置 gitignore walker。

## 已知限制

- 终端使用内置 vt10x 全屏仿真，支持备用屏幕、光标定位、滚动区域和常见 SGR；暂不支持鼠标上报、sixel/图像协议和复杂 IME 预编辑，极少数依赖这些能力的 TUI 仍建议用系统终端。
- 其它语言只提供语法高亮（JSON/YAML/TOML/Markdown）与普通编辑：不会启动 LSP、格式化、调试或质量检测；纯文本文件不高亮。
- 浮层统一使用半透明遮罩 + 不透明卡片，不抓屏、不做背景模糊，减少内存与首帧卡顿（Gio 无 CSS `backdrop-filter`）。
- 暂未实现多光标、缩略图、插件系统；调试已支持表达式求值、watch 监视列表和条件断点，但还没有 watch 面板独立窗口和测试资源管理器树。
- 代码折叠当前为只读块折叠（展开后恢复编辑）。
- Git 冲突提供本地/远程/结果三栏合并编辑器，整侧采用与两边保留；尚未做逐 hunk 三方差异选择；未跟踪目录以提示代替逐文件展开；状态最多显示 500 项。
- 自动安装需要网络与可用的 Go 工具链；`go` 本身无法由 Lumen 下载，缺失时卡片会提示先安装 Go。
- 仓库内 `third_party/gvcode` 是针对上游 gvcode v0.8.2 的最小本地 fork（`WithOccurrenceHighlight` 同时关闭光标单词与选区的全文出现处高亮；`TextView.SetCaret(0,0)` 直接归零并跳过全文档 `fakeLayout`），通过 `go.mod` 的 `replace` 使用。
- 仅面向 Windows（ConPTY、DAP 进程隐藏、窗口适配、Win32 资源均为 Windows 实现）。

## 图标与资源

- `internal/app/assets/icon.ico` / `internal/app/assets/icon.png` 是 Gopher 标志的位图版本；Go 矢量版本在 `internal/app/logo.go`（标题栏、欢迎页、关于卡片）。
- `scripts/gen-icon.py` 可从零重新生成位图（需要 Pillow）。
- `rsrc_windows_amd64.syso` / `rsrc_windows_arm64.syso` 让资源管理器与任务栏直接显示 Gopher；`scripts/build.ps1`
  会在图标比 syso 新时自动调用 `go-winres` 重新生成，并在构建后刷新 Explorer 图标缓存。若固定到任务栏的旧快捷方式仍显示旧图标，请取消固定后重新固定。

```powershell
go install github.com/tc-hib/go-winres@latest
go-winres simply --arch amd64,arm64 --manifest none --icon internal/app/assets/icon.ico `
  --product-name Lumen --product-version 1.1.0 --file-version 1.1.0 `
  --file-description "Lumen - Go IDE" --copyright "Copyright 2026 Lumen"
go build -trimpath -ldflags "-H windowsgui" -o lumen.exe .
```
