package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
		// Keep the buffer's line endings: gvcode detects them from the text it
		// is given, so a CRLF file restored from an LF-only draft would be
		// rewritten with LF endings and the conflict check could not see it.
		if err := writeFileAtomic(filepath.Join(dir, file), encodedText(tab, text)); err != nil {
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
	// Merge with the previous manifest. A second crash must not orphan the
	// drafts of the first one: their files are still on disk, but the manifest
	// is the only index the recovery prompt uses. If the manifest is damaged,
	// refuse to overwrite it with a partial list so the old index stays intact
	// for diagnosis/manual recovery.
	older, err := readDraftManifest()
	if err != nil {
		return
	}
	drafts = mergeDraftEntries(drafts, older)
	data, err := json.MarshalIndent(drafts, "", "  ")
	if err != nil {
		return
	}
	_ = writeFileAtomic(draftManifestPath(), data)
}

// readDraftManifest loads the manifest of a previous forced exit. A missing
// manifest simply means there is nothing to merge; a damaged one is reported as
// an error so callers do not quietly overwrite the only index of older drafts.
func readDraftManifest() ([]draftEntry, error) {
	data, err := os.ReadFile(draftManifestPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var drafts []draftEntry
	if err := json.Unmarshal(data, &drafts); err != nil {
		return nil, fmt.Errorf("draft manifest %s: %w", draftManifestPath(), err)
	}
	return drafts, nil
}

// mergeDraftEntries keeps the fresh entries and appends the older ones whose
// path is not covered yet. Entries are keyed by path so a buffer that is still
// dirty appears only once.
func mergeDraftEntries(fresh, older []draftEntry) []draftEntry {
	seen := make(map[string]bool, len(fresh)+len(older))
	out := make([]draftEntry, 0, len(fresh)+len(older))
	for _, d := range fresh {
		key := strings.ToLower(d.Path)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	for _, d := range older {
		key := strings.ToLower(d.Path)
		if seen[key] || d.File == "" {
			continue
		}
		// Only keep an older entry whose draft file is still on disk.
		if _, err := os.Stat(filepath.Join(draftDir(), d.File)); err != nil {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	return out
}

// loadDrafts reads the manifest left by a previous forced exit. Draft contents
// are only loaded when the user asks to recover them.
func (a *App) loadDrafts() {
	drafts, err := readDraftManifest()
	if err != nil {
		a.status = "草稿清单解析失败，已保留原文件"
		return
	}
	if len(drafts) == 0 {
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
	recovered, skipped, conflicted := 0, 0, 0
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
		// The file may have been edited on disk after the crash. The usual
		// case is that the disk still holds the pre-crash content, and the
		// draft is the newer version — restoring it is exactly what the user
		// asked for. Only a file that was touched *after* the crash may have
		// content worth protecting, so the modification time decides, not the
		// mere difference in content.
		diskDiffers := false
		if disk, derr := os.ReadFile(draft.Path); derr == nil {
			diskDiffers = fileContentHash(disk) != fileContentHash(data)
		}
		editedAfterCrash := false
		if diskDiffers {
			crashAt := draft.SavedAt
			if fi, ferr := os.Stat(filepath.Join(draftDir(), draft.File)); ferr == nil {
				crashAt = fi.ModTime()
			}
			if fi, ferr := os.Stat(draft.Path); ferr == nil && fi.ModTime().After(crashAt) {
				editedAfterCrash = true
			}
		}
		tab.Editor.SetText(string(data))
		tab.Dirty = true
		tab.DraftFile = draft.File
		if editedAfterCrash {
			// The baseline now describes the draft instead of the file on
			// disk, so externalSaveConflict reports the difference and the
			// conflict card asks the user before anything is overwritten.
			tab.loadedHash = fileContentHash(data)
			tab.hashReady = true
			conflicted++
		}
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
		_ = writeFileAtomic(draftManifestPath(), data)
	}
	if recovered > 0 {
		a.status = "已恢复 " + itoa(recovered) + " 个未保存草稿"
		if conflicted > 0 {
			a.status += "（" + itoa(conflicted) + " 个文件在崩溃后被外部修改，保存前会再次确认）"
		}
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
		_ = writeFileAtomic(draftManifestPath(), data)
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
