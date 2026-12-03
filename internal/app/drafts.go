package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// A draft is a crash/forced-exit snapshot of one dirty buffer. Drafts are
// written only when the process closes while buffers are dirty (Alt+F4, Task
// Manager, a panic), and offered back on the next launch. Normal saves and the
// custom close dialog do not create them.
type draftEntry struct {
	Path    string    `json:"path"`
	Name    string    `json:"name"`
	SavedAt time.Time `json:"savedAt"`
	File    string    `json:"file"`
}

var draftDirOverride string

func draftDir() string {
	if draftDirOverride != "" {
		return draftDirOverride
	}
	return filepath.Join(lumenStateDir(), "drafts")
}

func draftManifestPath() string {
	return filepath.Join(draftDir(), "manifest.json")
}

// saveOpenDrafts persists every dirty buffer and updates the manifest. It is
// called from the DestroyEvent path, after which Gio's event loop is gone.
func (a *App) saveOpenDrafts() {
	drafts := make([]draftEntry, 0, 4)
	dir := draftDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	for _, tab := range a.allTabs() {
		if tab == nil || !tab.Dirty || tab.Path == "" || tab.Preview || tab.Editor == nil {
			continue
		}
		text := tab.Editor.Text()
		if tab.FoldFull != "" {
			text = tab.FoldFull
		}
		sum := sha256.Sum256([]byte(tab.Path))
		file := hex.EncodeToString(sum[:]) + ".draft"
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600); err != nil {
			continue
		}
		drafts = append(drafts, draftEntry{
			Path: tab.Path, Name: tab.Name(), SavedAt: time.Now(), File: file,
		})
	}
	if len(drafts) == 0 {
		// Keep an older crash manifest: a clean normal exit must not discard
		// drafts the user has not had a chance to recover yet.
		return
	}
	data, err := json.MarshalIndent(drafts, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(draftManifestPath(), data, 0o600)
}

// loadDrafts reads the manifest left by a previous forced exit. Draft contents
// are only loaded when the user asks to recover them.
func (a *App) loadDrafts() {
	data, err := os.ReadFile(draftManifestPath())
	if err != nil {
		return
	}
	var drafts []draftEntry
	if err := json.Unmarshal(data, &drafts); err != nil {
		return
	}
	a.drafts = drafts
	if n := len(drafts); n > 0 && (a.status == "就绪" || a.status == "") {
		a.status = "发现 " + itoa(n) + " 个未保存草稿，可在命令面板恢复"
	}
}

// recoverDrafts opens the original files, restores the snapshot text and marks
// the tabs dirty. Entries whose original path no longer exists are kept for a
// later manual recovery instead of being silently discarded.
func (a *App) recoverDrafts() {
	if len(a.drafts) == 0 {
		a.status = "没有可恢复的草稿"
		return
	}
	recovered, skipped := 0, 0
	remaining := make([]draftEntry, 0, len(a.drafts))
	for _, draft := range a.drafts {
		data, err := os.ReadFile(filepath.Join(draftDir(), draft.File))
		if err != nil {
			skipped++
			continue
		}
		if st, err := os.Stat(draft.Path); err != nil || st.IsDir() {
			skipped++
			remaining = append(remaining, draft)
			continue
		}
		tab := a.openFile(draft.Path)
		if tab == nil || tab.Editor == nil {
			skipped++
			remaining = append(remaining, draft)
			continue
		}
		tab.Editor.SetText(string(data))
		tab.Dirty = true
		tab.DraftFile = draft.File
		a.onEditorChange(tab)
		recovered++
		// Keep the draft file until this buffer is saved successfully. If the
		// process dies again before saving, the next launch must still recover.
		remaining = append(remaining, draft)
	}
	a.drafts = remaining
	if len(remaining) == 0 {
		_ = os.Remove(draftManifestPath())
	} else if data, err := json.MarshalIndent(remaining, "", "  "); err == nil {
		_ = os.WriteFile(draftManifestPath(), data, 0o600)
	}
	if recovered > 0 {
		a.status = "已恢复 " + itoa(recovered) + " 个未保存草稿"
		if a.showDrawer {
			a.drawerTab = 0
			a.updateProblems()
		}
	} else if skipped > 0 {
		a.status = "草稿无法恢复：原文件不存在"
	}
}

// clearDraftFor removes the crash snapshot for tab after a successful save.
// It is a no-op for normal tabs that were never recovered from a draft.
func (a *App) clearDraftFor(tab *Tab) {
	if tab == nil || tab.DraftFile == "" {
		return
	}
	file := tab.DraftFile
	tab.DraftFile = ""
	_ = os.Remove(filepath.Join(draftDir(), file))
	remaining := a.drafts[:0]
	for _, d := range a.drafts {
		if d.File != file {
			remaining = append(remaining, d)
		}
	}
	a.drafts = remaining
	if len(a.drafts) == 0 {
		_ = os.Remove(draftManifestPath())
		return
	}
	if data, err := json.MarshalIndent(a.drafts, "", "  "); err == nil {
		_ = os.WriteFile(draftManifestPath(), data, 0o600)
	}
}

// discardDrafts removes every saved draft. Used after the user decides not to
// recover after a forced exit.
func (a *App) discardDrafts() {
	for _, d := range a.drafts {
		_ = os.Remove(filepath.Join(draftDir(), d.File))
	}
	_ = os.Remove(draftManifestPath())
	a.drafts = nil
	a.status = "已丢弃未保存草稿"
}
