# Lumen v1.1.0 发布步骤

本文是 **v1.1.0** 的人工发布清单。代码、Windows 构建产物和发布说明已准备好；
创建 GitHub Release 的动作由维护者执行。

## 0. 本次发布物

| 文件 | 说明 |
|---|---|
| `dist/Lumen.exe` | Windows x64 GUI 可执行文件，已内嵌 Gopher 图标和产品版本 1.1.0 |
| `dist/Lumen-1.1.0-windows-amd64.zip` | 发布用压缩包，内含 `Lumen.exe`、`README.md`、`LICENSE` |
| `dist/SHA256SUMS.txt` | 两个产物的 SHA-256 校验值 |

重新构建后必须重新生成 zip 和 `SHA256SUMS.txt`，并同步更新
[RELEASE_NOTES.md](RELEASE_NOTES.md) 中的哈希。

## 1. 发布前验证

在仓库根目录执行：

```powershell
.\scripts\checks.ps1 -SkipLive
.\scripts\build.ps1 -Out dist\Lumen.exe
go build -trimpath -ldflags "-s -w -H windowsgui" -o dist\Lumen.exe .
```

`checks.ps1` 应输出 `ALL CHECKS PASSED`；启动 `dist\Lumen.exe` 确认窗口正常打开、
关闭后进程退出码为 0。

确认版本元数据：

```powershell
(Get-Item dist\Lumen.exe).VersionInfo |
  Select-Object ProductName, ProductVersion, FileVersion, FileDescription
```

预期：

```text
ProductName    : Lumen
ProductVersion : 1.1.0
FileVersion    : 1.1.0
FileDescription: Lumen - Go IDE
```

## 2. 重新打包

```powershell
$zip = 'dist\Lumen-1.1.0-windows-amd64.zip'
Remove-Item $zip -ErrorAction SilentlyContinue
Compress-Archive -LiteralPath 'dist\Lumen.exe','README.md','LICENSE' `
  -DestinationPath $zip -CompressionLevel Optimal

# 校验文件（GitHub Release 可一并上传）
$exeHash = (Get-FileHash 'dist\Lumen.exe' -Algorithm SHA256).Hash.ToLower()
$zipHash = (Get-FileHash $zip -Algorithm SHA256).Hash.ToLower()
@(
  "$zipHash  Lumen-1.1.0-windows-amd64.zip"
  "$exeHash  Lumen.exe"
) | Set-Content 'dist\SHA256SUMS.txt' -Encoding ascii
Get-Content 'dist\SHA256SUMS.txt'
```

## 3. 推送代码

本次代码改动应已经在 `main` 上：

```powershell
git status
git log --oneline -3
git push origin main
```

如果发布前又改过代码，先重新执行第 1、2 步，再提交并推送。

## 4. 打标签

发布版本使用带注释标签：

```powershell
git tag -a v1.1.0 -m "Lumen v1.1.0"
git push origin v1.1.0
```

确认标签指向的提交就是刚刚推送的 `main` HEAD：

```powershell
git rev-parse HEAD
git rev-list -n 1 v1.1.0
```

两行输出必须一致。

## 5. 创建 GitHub Release

### 方式 A：网页

1. 打开 <https://github.com/flairamos/lumen/releases/new>。
2. **Choose a tag** 选择 `v1.1.0`。
3. **Release title**：`Lumen v1.1.0 — Go IDE 稳定版`。
4. **Describe this release**：粘贴 [RELEASE_NOTES.md](RELEASE_NOTES.md) 的内容。
5. 上传附件：
   - `dist/Lumen-1.1.0-windows-amd64.zip`
   - 可选：`dist/Lumen.exe`
   - 可选：`dist/SHA256SUMS.txt`
6. 勾选 **Set as the latest release**，点击 **Publish release**。

### 方式 B：GitHub CLI

如果已安装并登录 `gh`：

```powershell
gh release create v1.1.0 `
  'dist/Lumen-1.1.0-windows-amd64.zip' `
  'dist/Lumen.exe' `
  'dist/SHA256SUMS.txt' `
  --title "Lumen v1.1.0 — Go IDE 稳定版" `
  --notes-file docs/RELEASE_NOTES.md `
  --latest
```

## 6. 发布后检查

- Release 页面显示 `v1.1.0` 标签、压缩包、可执行文件和校验文件。
- 下载 zip 解压后 `Lumen.exe` 可启动；Windows SmartScreen 可能提示未知发布者，
  这是未做代码签名的正常现象。
- 校验下载文件：

```powershell
Get-FileHash .\Lumen-1.1.0-windows-amd64.zip -Algorithm SHA256
# 与 dist\SHA256SUMS.txt 第一行对比（忽略大小写）
```

## 7. 本次发布的注意点

- `dist/` 是本地产物目录，已加入 `.gitignore`，不会提交到仓库。
- 若重新构建，exe/zip 的哈希会变化，必须同步更新
  [RELEASE_NOTES.md](RELEASE_NOTES.md)。
- 不要 force-push `main`；`v1.1.0` 标签一旦发布应保持不变。
