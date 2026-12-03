# Lumen — VSCode-style workbench roadmap

Status: Phase 1 (workbench shell), Phase 2 (commands/keymap) and the classic
UI cleanup landed. Phase 3 has breadcrumbs, symbol navigation, tab dragging and
full editor groups. The source-control panel has GitLens-style blame/history.
The remaining Phase 3 work is the gvcode core: virtualised layout and
multi-cursor.

Lumen is MIT licensed. The goal is a VSCode-like workbench implemented in Go and
Gio, optimised for Go development, not a byte-for-byte VSCode clone and not a
VSCode extension-host replacement.

## Decisions

- Keep Go + Gio. Reuse the existing LSP/DAP/Git/search/terminal services and the
  forked `gvcode` editor.
- Add a real workbench shell: activity bar, sidebar, editor column, bottom panel,
  status bar, command palette and configurable keybindings. The classic floating
  tree/drawer shell has been removed.
- Keep the root clean: `main.go` is flags-only; product code lives under
  `internal/app`, with protocol clients in `internal/lsp`, `internal/dap`,
  `internal/conpty` and `internal/searchfiles`.
- Do not implement the VSCode extension API or marketplace. Provide a smaller,
  documented Lumen extension API instead.
- Avoid copying VSCode trademarks, icons, marketplace assets or product names.

## Architecture

```
main.go                                  flags only
internal/app
  ├─ App (UI state + services)
  ├─ view_workbench.go / view_shell.go   workbench chrome
  ├─ view_editor.go / gvcode             editor groups and tabs
  ├─ view_overlays.go                    modals, palette, settings, diff
  ├─ commands.go                         command registry + keymap
  ├─ git_*/lsp_*/debug_*/terminal_*      services
  └─ extension host (planned)            commands, contributions, WASM
internal/lsp / dap / conpty / searchfiles protocol + platform clients
```

The service layer is protocol based (LSP, DAP, `git`, ConPTY, ripgrep). The view
layer must not own long-running work; background results are queued to the UI
goroutine through `uiTasks`.

## Phases

### Phase 1 — Workbench shell (landed)

- Activity bar: Explorer, Search, Source Control, Run and Debug, Extensions.
- Sidebar with Explorer/Search/SCM/Debug/Extensions pages.
- Editor column with VSCode-style flat tabs and breadcrumbs.
- Bottom panel for Problems/Source Control/Terminal/Debug.
- Status bar and title bar layout controls.
- Resizable sidebar/panel with persisted sizes.
- Classic shell removed; only the workbench remains.

Acceptance: layout renders headlessly, sidebar/panel resizing persists, tests
pass, no service regressions.

### Phase 2 — Command and keybinding system (landed)

- Command registry (`commands.go`): stable `id`, label, category, default
  chords and `Run`. Palette and the shortcuts overlay are generated from it.
- Shortcut dispatch is data-driven: every command contributes `key.Filter`s,
  so no more hard-coded key switch. Exact modifier matching fixes the old
  Ctrl+S / Ctrl+Alt+S and Ctrl+K / Ctrl+Alt+K aliasing.
- `Settings.Keybindings` overrides defaults; an empty string unbinds a command.
  The shortcuts overlay shows every command, including unbound ones, and
  supports click-to-rebind, Backspace-to-unbind and Esc-to-cancel.
- Exported hooks for the future extension host: `RegisterCommand` and
  `ExecuteCommand`.
- Still pending: `when` clauses for context-sensitive shortcuts.

Example:

```json
{
  "keybindings": {
    "file.save": "Ctrl+Shift+S",
    "file.saveAll": ""
  }
}
```

The override replaces that command's defaults; invalid chords are ignored.

### Phase 3 — Editor area (in progress)

- Breadcrumbs: workspace-relative path segments plus clickable LSP document
  symbols at the caret (`lumen › internal › app › commands.go › (*App).builtinCommands`).
  Path segments reveal the file in Explorer; symbol segments jump to declarations.
- Tab drag reordering plus `Ctrl+Shift+PageUp/PageDown`.
- Full editor groups: each pane has its own tab strip, active tab and close
  control; clicking a pane focuses it, and opening an existing file switches to
  its group. Split right/down and close-group are in the command palette.
- Preview tabs and cross-group tab dragging are still pending.
- Editor core work: viewport-virtualised layout, incremental tokenisation,
  multi-cursor, minimap (optional), better IME/selection tests.
- Fix the current gvcode limit (all paragraphs laid out eagerly; >4000 lines
  falls back to a read-only viewer).

### Phase 4 — Panels and terminal

- Full sidebar Explorer (virtualised tree, drag/drop, rename/delete, open editors).
- Search page with include/exclude/replace.
- Source Control page with staging and diff entry points.
- GitLens-style views: current-line blame, clickable commit history with graph,
  workspace/file history scope, commit diff, blame hash copy, stash actions.
- Debug page with call stack, variables, watch and breakpoints.
- Bottom panel tabs: Problems, Output, Debug Console, Terminal.
- Terminal tabs and split terminals; shell integration and task runner.

### Phase 5 — Extension host MVP

- WASM extensions (`GOOS=wasip1 GOARCH=wasm`) hosted with a pure-Go runtime.
- Manifest contributions: commands, menus, keybindings, settings, status bar
  items, tree views.
- Capability-based host API; no ambient filesystem or process access.
- Optional external-process extensions over JSON-RPC for heavy tools.
- A Go SDK module and `lumen ext new/build/install` commands.

### Phase 6 — VSCode-like depth

- Diff editor, Git graph/staging workflow, debug console, tasks, snippets,
  workspace trust, settings sync (local first), profiles, auto-update.

## Extension API sketch

```
extensions/<publisher>.<name>/
  extension.json
  main.wasm
```

`extension.json`:

```json
{
  "id": "acme.go-tools",
  "name": "Go Tools",
  "version": "0.1.0",
  "api": 1,
  "activation": ["onCommand:acme.goTools.run"],
  "contributes": {
    "commands": [
      { "id": "acme.goTools.run", "title": "Run Go Tools", "category": "Go" }
    ],
    "menus": {
      "commandPalette": [{ "command": "acme.goTools.run", "when": "editorLangId == go" }]
    },
    "keybindings": [
      { "command": "acme.goTools.run", "key": "ctrl+alt+g" }
    ]
  }
}
```

API v1 (small on purpose):

- `commands.register(id, handler)`
- `commands.execute(id, args)`
- `workspace.root`, `workspace.readFile`, `workspace.writeFile` (permissioned)
- `workspace.onDidSave`, `workspace.onDidChangeTextDocument`
- `window.showMessage`, `window.showQuickPick`, `window.showInputBox`
- `editor.activeDocument`, `editor.selection`, `editor.edit`
- `configuration.get`
- `statusBar.createItem`
- `output.createChannel`

UI is contributed declaratively. Extensions do not draw Gio widgets directly;
that keeps the host stable and avoids passing pointers across the WASM boundary.

## Performance budgets

Measured on the development machine (Intel Core Ultra 5 125H):

| Workload | Current |
|---|---|
| `goSyntaxTokens`, 1k lines | ~2.5 ms, ~6.7 MB alloc |
| `goSyntaxTokens`, 10k lines | ~43 ms, ~70 MB alloc |

Rules:

- Keystroke-to-paint under 16 ms for files the normal editor accepts.
- 100k-line editing is a Phase 3 target; until then large files are read-only.
- No per-frame allocations proportional to file size.
- Background work never touches App state off the UI goroutine.

## Non-goals

- VSCode extension binary/API compatibility and the VSCode marketplace.
- Electron/Chromium embedding.
- Pixel-perfect copies of VSCode artwork or branding.
- Remote SSH/containers/notebooks until the core workbench is stable.
