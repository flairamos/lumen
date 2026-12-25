package app

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Advanced command group (S7).
//
// Everything here follows the same rules as the rest of the source-control
// code: write operations start as fresh snapshots, are validated before the
// command line is built (never through a shell), run through gitAction so the
// workspace trust gate applies, and destructive operations show the shared
// confirmation card first. Plain `--force` is never offered.

// --- validation helpers ---------------------------------------------------

// hexOnly reports whether s is a non-empty lower/upper-case hex string.
func hexOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// gitHashArgValid accepts an abbreviated or full commit hash. Only hex digits
// are allowed, so the value can never be parsed as an option or pathspec.
func gitHashArgValid(hash string) bool {
	hash = strings.TrimSpace(hash)
	return len(hash) >= 7 && len(hash) <= 40 && hexOnly(hash)
}

func shortCommitHash(hash string) string {
	if len(hash) > 8 {
		return hash[:8]
	}
	return hash
}

// gitResolveCommitish resolves a branch, tag or revision to a full commit hash.
// The resolved hash is what callers put on the command line, so an arbitrary
// user string never becomes a git argument.
func gitResolveCommitish(root, raw string) (string, error) {
	value, ok := sanitizeGitHistoryText(raw, 200)
	if !ok || value == "" {
		return "", fmt.Errorf("无效的引用")
	}
	out, err := runGitTimeout(root, 8*time.Second, "rev-parse", "--verify", "--quiet", value+"^{commit}")
	if err != nil {
		return "", err
	}
	hash := strings.TrimSpace(out)
	if !gitHashArgValid(hash) {
		return "", fmt.Errorf("引用不是提交")
	}
	return hash, nil
}

// gitTagNameValid applies check-ref-format to the would-be tag name and rejects
// the obviously hostile shapes first, so `git tag -d <name>` never sees an
// option-like value.
func gitTagNameValid(repo, name string) bool {
	value, ok := sanitizeGitHistoryText(name, 200)
	if !ok || value == "" {
		return false
	}
	if strings.ContainsAny(value, " ~^:?*[\\") ||
		strings.Contains(value, "..") || strings.Contains(value, "@{") ||
		strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") ||
		strings.HasSuffix(value, ".") || strings.Contains(value, "//") {
		return false
	}
	_, err := runGitTimeout(repo, 5*time.Second, "check-ref-format", "refs/tags/"+value)
	return err == nil
}

// gitRemoteNameValid keeps remote names to the conservative character set git
// documents, which also makes them safe as argv entries.
func gitRemoteNameValid(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '-', r == '_':
		default:
			return false
		}
	}
	if name == "." || name == ".." || strings.HasSuffix(name, ".lock") {
		return false
	}
	return true
}

// gitRemoteURLValid rejects empty, oversized, option-like and control-character
// URLs. The URL is still passed as a single argv entry, never a shell word.
func gitRemoteURLValid(raw string) bool {
	url := strings.TrimSpace(raw)
	if url == "" || len(url) > 2048 || strings.HasPrefix(url, "-") {
		return false
	}
	for _, r := range url {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// gitResetModeValid accepts only the three reset modes the UI offers.
func gitResetModeValid(mode string) bool {
	switch strings.TrimPrefix(strings.TrimSpace(mode), "--") {
	case "soft", "mixed", "hard":
		return true
	}
	return false
}

// gitPullArgs builds the pull argv for one strategy. Only the three strategies
// exposed by the UI are accepted; an empty strategy means git's default.
func gitPullArgs(strategy string) ([]string, bool) {
	switch strategy {
	case "", "--ff-only", "--rebase", "--no-ff":
		args := []string{"pull"}
		if strategy != "" {
			args = append(args, strategy)
		}
		return args, true
	}
	return nil, false
}

// --- tags -----------------------------------------------------------------

// openGitCreateTagAt asks for a tag name and creates it at rev ("" = HEAD).
func (a *App) openGitCreateTagAt(rev string) {
	title := "新建标签"
	if strings.TrimSpace(rev) != "" {
		title = "新建标签（在 " + shortCommitHash(rev) + "）"
	}
	a.openGitPrompt(title, "标签名称", "", func(name string) {
		a.gitCreateTag(name, rev)
	})
}

func (a *App) gitCreateTag(name, rev string) {
	name = strings.TrimSpace(name)
	rev = strings.TrimSpace(rev)
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if name == "" {
		a.gitNotify("标签名称不能为空")
		return
	}
	a.gitAction("创建标签…", "已创建标签 "+name, false, func() error {
		if !gitTagNameValid(repo, name) {
			return fmt.Errorf("无效的标签名称")
		}
		target := "HEAD"
		if rev != "" {
			hash, err := gitResolveCommitish(repo, rev)
			if err != nil {
				return fmt.Errorf("无效的提交: %s", rev)
			}
			target = hash
		}
		_, err := runGitTimeout(repo, 20*time.Second, "tag", name, target)
		return err
	})
}

// parseGitTagList parses `git tag --list` output, bounded by max.
func parseGitTagList(out string, max int) []string {
	var tags []string
	for _, raw := range strings.Split(out, "\n") {
		tag := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if tag == "" {
			continue
		}
		tags = append(tags, tag)
		if max > 0 && len(tags) >= max {
			break
		}
	}
	return tags
}

// pickGitDeleteTag offers the repository's tags in the shared picker.
func (a *App) pickGitDeleteTag() {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	go func() {
		out, err := runGitTimeout(repo, 10*time.Second, "tag", "--list", "--sort=-creatordate")
		a.post(func() {
			if a.gitRepoRoot() != repo {
				return
			}
			if err != nil {
				a.gitNotify("读取标签失败: " + shortGitError(err))
				return
			}
			tags := parseGitTagList(out, 300)
			if len(tags) == 0 {
				a.gitNotify("仓库中还没有标签")
				return
			}
			items := make([]pickerItem, 0, len(tags))
			for _, tag := range tags {
				tag := tag
				items = append(items, pickerItem{
					Icon: "T", Label: tag, Detail: "删除标签",
					Run: func() { a.askGitDeleteTag(tag) },
				})
			}
			a.openPicker("删除标签", items)
		})
	}()
}

// askGitDeleteTag confirms and then deletes one tag.
func (a *App) askGitDeleteTag(name string) {
	if strings.TrimSpace(name) == "" {
		return
	}
	a.openGitConfirm("删除标签", "删除标签 "+name+"？此操作不可撤销。", true, func() {
		a.gitDeleteTag(name)
	})
}

func (a *App) gitDeleteTag(name string) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	a.gitAction("删除标签…", "已删除标签 "+name, false, func() error {
		if !gitTagNameValid(repo, name) {
			return fmt.Errorf("无效的标签名称")
		}
		_, err := runGitTimeout(repo, 20*time.Second, "tag", "-d", name)
		return err
	})
}

// --- reset ----------------------------------------------------------------

// askGitReset offers soft / mixed / hard for one target commit. Only --hard
// asks for confirmation; soft and mixed keep the working tree.
func (a *App) askGitReset(hash, subject string) {
	hash = strings.TrimSpace(hash)
	if !gitHashArgValid(hash) {
		a.gitNotify("无效的提交哈希")
		return
	}
	short := shortCommitHash(hash)
	items := []pickerItem{
		{Icon: "↺", Label: "软重置（--soft）", Detail: "移动分支指针，保留索引与工作区改动", Run: func() {
			a.askGitSoftReset(hash, "soft", subject)
		}},
		{Icon: "↺", Label: "混合重置（--mixed）", Detail: "重置索引，保留工作区文件", Run: func() {
			a.askGitSoftReset(hash, "mixed", subject)
		}},
		{Icon: "!", Label: "硬重置（--hard）", Detail: "丢弃索引与工作区改动，需要确认", Run: func() {
			a.askGitHardReset(hash, subject)
		}},
	}
	a.openPicker("重置当前分支到 "+short, items)
}

// askGitSoftReset confirms a --soft/--mixed reset. Both keep the working tree
// but rewrite the index, so they still need an explicit confirmation card.
func (a *App) askGitSoftReset(hash, mode, subject string) {
	// Validate before the card: a malformed hash must not be offered as a
	// confirmable action. The card promises that the working tree is kept, so
	// only the two modes that keep it may be routed through here; --hard has
	// its own card.
	mode = strings.TrimPrefix(strings.TrimSpace(mode), "--")
	if !gitHashArgValid(hash) || (mode != "soft" && mode != "mixed") {
		a.gitNotify("无效的重置参数")
		return
	}
	detail := shortCommitHash(hash)
	if subject = strings.TrimSpace(subject); subject != "" {
		detail += "（" + subject + "）"
	}
	label := "软重置"
	msg := label + "当前分支到 " + detail + "？"
	if mode == "mixed" {
		label = "混合重置"
		// --mixed rewrites the index but keeps the working tree; --soft only
		// moves the branch pointer and leaves the index alone. The card has to
		// say exactly what happens.
		msg += "索引状态将被改写，工作区文件保留，此操作不可撤销。"
	} else {
		msg += "只移动分支指针，索引与工作区改动都会保留，此操作不可撤销。"
	}
	a.openGitConfirm(label+"分支", msg, true, func() {
		a.gitResetTo(hash, mode)
	})
}

func (a *App) askGitHardReset(hash, subject string) {
	detail := shortCommitHash(hash)
	if subject = strings.TrimSpace(subject); subject != "" {
		detail += "（" + subject + "）"
	}
	msg := "硬重置当前分支到 " + detail + "？索引与工作区中未提交的改动将被丢弃，此操作不可撤销。"
	a.openGitConfirm("硬重置分支", msg, true, func() {
		a.gitResetTo(hash, "hard")
	})
}

func (a *App) gitResetTo(hash, mode string) {
	hash = strings.TrimSpace(hash)
	mode = strings.TrimPrefix(strings.TrimSpace(mode), "--")
	if !gitHashArgValid(hash) || !gitResetModeValid(mode) {
		a.gitNotify("无效的重置参数")
		return
	}
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	a.gitAction("重置分支…", "已重置到 "+shortCommitHash(hash), false, func() error {
		_, err := runGitTimeout(repo, 30*time.Second, "reset", "--"+mode, hash)
		return err
	})
}

// --- revert / cherry-pick -------------------------------------------------

// askGitRevert confirms and then creates a revert commit.
func (a *App) askGitRevert(hash, subject string) {
	hash = strings.TrimSpace(hash)
	if !gitHashArgValid(hash) {
		a.gitNotify("无效的提交哈希")
		return
	}
	detail := shortCommitHash(hash)
	if subject = strings.TrimSpace(subject); subject != "" {
		detail += "（" + subject + "）"
	}
	a.openGitConfirm("回退提交", "回退提交 "+detail+"？将生成一个新的反向提交。", false, func() {
		a.gitRevertCommit(hash)
	})
}

func (a *App) gitRevertCommit(hash string) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	a.gitAction("回退提交…", "已回退提交 "+shortCommitHash(hash), false, func() error {
		// --no-edit is mandatory: without it git would open an interactive
		// editor that a windowless GUI process cannot show.
		_, err := runGitTimeout(repo, 60*time.Second, "revert", "--no-edit", hash)
		return err
	})
}

// askGitCherryPick confirms and then picks one commit onto the current branch.
func (a *App) askGitCherryPick(hash, subject string) {
	hash = strings.TrimSpace(hash)
	if !gitHashArgValid(hash) {
		a.gitNotify("无效的提交哈希")
		return
	}
	detail := shortCommitHash(hash)
	if subject = strings.TrimSpace(subject); subject != "" {
		detail += "（" + subject + "）"
	}
	a.openGitConfirm("拣选提交", "将提交 "+detail+" 拣选到当前分支？若有冲突需要手动解决。", false, func() {
		a.gitCherryPickCommit(hash)
	})
}

func (a *App) gitCherryPickCommit(hash string) {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	a.gitAction("拣选提交…", "已拣选提交 "+shortCommitHash(hash), false, func() error {
		_, err := runGitTimeout(repo, 60*time.Second, "cherry-pick", hash)
		return err
	})
}

// --- remotes --------------------------------------------------------------

// gitRemoteEntry is one configured remote.
type gitRemoteEntry struct {
	Name string
	URL  string
}

// parseGitRemoteList parses `git remote -v`: "<name>\t<url> (fetch|push)".
// Only the first URL per remote is kept (the fetch URL), which is what the
// management UI shows.
func parseGitRemoteList(out string) []gitRemoteEntry {
	seen := make(map[string]bool)
	var entries []gitRemoteEntry
	for _, raw := range strings.Split(out, "\n") {
		fields := strings.Fields(strings.TrimSuffix(raw, "\r"))
		if len(fields) < 2 {
			continue
		}
		name, url := fields[0], fields[1]
		if name == "" || url == "" || seen[name] {
			continue
		}
		seen[name] = true
		entries = append(entries, gitRemoteEntry{Name: name, URL: url})
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries
}

func loadGitRemoteEntries(root string) ([]gitRemoteEntry, error) {
	out, err := runGitTimeout(root, 8*time.Second, "remote", "-v")
	if err != nil {
		return nil, err
	}
	return parseGitRemoteList(out), nil
}

// openGitRemoteManager lists the remotes and the management actions.
func (a *App) openGitRemoteManager() {
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	go func() {
		entries, err := loadGitRemoteEntries(repo)
		a.post(func() {
			if a.gitRepoRoot() != repo {
				return
			}
			if err != nil {
				a.gitNotify("读取远端失败: " + shortGitError(err))
				return
			}
			items := []pickerItem{{
				Icon: "+", Label: "添加远端…", Detail: "git remote add", Run: a.openGitRemoteAdd,
			}}
			for _, entry := range entries {
				entry := entry
				items = append(items,
					pickerItem{Icon: "⇄", Label: "修改 URL · " + entry.Name, Detail: entry.URL, Run: func() {
						a.openGitRemoteSetURL(entry.Name, entry.URL)
					}},
					pickerItem{Icon: "✎", Label: "重命名 · " + entry.Name, Detail: "git remote rename", Run: func() {
						a.openGitRemoteRename(entry.Name)
					}},
					pickerItem{Icon: "−", Label: "删除 · " + entry.Name, Detail: "仅删除本地配置，需要确认", Run: func() {
						a.askGitRemoteRemove(entry.Name)
					}},
				)
			}
			a.openPicker("远端管理", items)
		})
	}()
}

func (a *App) openGitRemoteAdd() {
	a.openGitPrompt("添加远端", "远端名称", "origin", func(name string) {
		a.openGitPrompt("添加远端", "远端 URL", "", func(url string) {
			a.gitRemoteAdd(name, url)
		})
	})
}

func (a *App) openGitRemoteSetURL(name, current string) {
	a.openGitPrompt("修改远端 URL · "+name, "远端 URL", current, func(url string) {
		a.gitRemoteSetURL(name, url)
	})
}

func (a *App) openGitRemoteRename(name string) {
	a.openGitPrompt("重命名远端 · "+name, "新名称", name, func(newName string) {
		a.gitRemoteRename(name, newName)
	})
}

func (a *App) askGitRemoteRemove(name string) {
	a.openGitConfirm("删除远端", "删除远端 "+name+"？只会删除本地仓库中的远端配置。", true, func() {
		a.gitRemoteRemove(name)
	})
}

func (a *App) gitRemoteAdd(name, url string) {
	name = strings.TrimSpace(name)
	url = strings.TrimSpace(url)
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !gitRemoteNameValid(name) {
		a.gitNotify("远端名称无效：只允许字母、数字、点、连字符和下划线")
		return
	}
	if !gitRemoteURLValid(url) {
		a.gitNotify("远端 URL 无效")
		return
	}
	a.gitAction("添加远端…", "已添加远端 "+name, false, func() error {
		_, err := runGitTimeout(repo, 20*time.Second, "remote", "add", name, url)
		return err
	})
}

func (a *App) gitRemoteSetURL(name, url string) {
	name = strings.TrimSpace(name)
	url = strings.TrimSpace(url)
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !gitRemoteNameValid(name) || !gitRemoteURLValid(url) {
		a.gitNotify("远端名称或 URL 无效")
		return
	}
	a.gitAction("修改远端 URL…", "已修改远端 "+name+" 的 URL", false, func() error {
		_, err := runGitTimeout(repo, 20*time.Second, "remote", "set-url", name, url)
		return err
	})
}

func (a *App) gitRemoteRename(oldName, newName string) {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !gitRemoteNameValid(oldName) || !gitRemoteNameValid(newName) || oldName == newName {
		a.gitNotify("远端名称无效或未变化")
		return
	}
	a.gitAction("重命名远端…", "已将远端 "+oldName+" 重命名为 "+newName, false, func() error {
		_, err := runGitTimeout(repo, 20*time.Second, "remote", "rename", oldName, newName)
		return err
	})
}

func (a *App) gitRemoteRemove(name string) {
	name = strings.TrimSpace(name)
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	if !gitRemoteNameValid(name) {
		a.gitNotify("远端名称无效")
		return
	}
	a.gitAction("删除远端…", "已删除远端 "+name, false, func() error {
		_, err := runGitTimeout(repo, 20*time.Second, "remote", "remove", name)
		return err
	})
}

// --- commit pickers for the command palette --------------------------------

// pickGitCommit runs run with a commit chosen from a picker. The visible history
// list is reused when it is populated; otherwise a short log is loaded first so
// the palette never blocks the frame loop.
func (a *App) pickGitCommit(title string, run func(gitCommit)) {
	if len(a.gitHistory) > 0 {
		a.showGitCommitPicker(title, a.gitHistory, run)
		return
	}
	repo := a.gitRepoRoot()
	if repo == "" {
		a.gitNotify("当前工作区不是 Git 仓库")
		return
	}
	go func() {
		commits, err := loadGitLog(repo, "", gitHistoryFilter{}, 50, 0)
		a.post(func() {
			if a.gitRepoRoot() != repo {
				return
			}
			if err != nil {
				a.gitNotify("读取提交失败: " + shortGitError(err))
				return
			}
			a.showGitCommitPicker(title, commits, run)
		})
	}()
}

func (a *App) showGitCommitPicker(title string, commits []gitCommit, run func(gitCommit)) {
	items := make([]pickerItem, 0, len(commits))
	for _, commit := range commits {
		commit := commit
		items = append(items, pickerItem{
			Icon:   "●",
			Label:  shortCommitHash(commit.Hash) + " " + commit.Subject,
			Detail: commit.Author + " · " + humanTime(commit.Date),
			Run:    func() { run(commit) },
		})
	}
	a.openPicker(title, items)
}

func (a *App) paletteGitReset() {
	a.pickGitCommit("重置当前分支到提交…", func(c gitCommit) { a.askGitReset(c.Hash, c.Subject) })
}

func (a *App) paletteGitRevert() {
	a.pickGitCommit("回退提交…", func(c gitCommit) { a.askGitRevert(c.Hash, c.Subject) })
}

func (a *App) paletteGitCherryPick() {
	a.pickGitCommit("拣选提交…", func(c gitCommit) { a.askGitCherryPick(c.Hash, c.Subject) })
}
