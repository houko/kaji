package workspace

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/modelview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Viewer surfaces of the editor pane (Paseo file panels: builtin:markdown, builtin:html, builtin:image and builtin:source), and the viewers of tables, 3D models, Office documents and media (state.MediaKind).
const (
	viewSource   = "source"
	viewMarkdown = "markdown"
	viewHTML     = "html"
	viewImage    = "image"
	viewTable    = "table"
	viewModel    = "model"
	viewBinary   = "binary"
	viewOffice   = "office"   // the editor of an Office document
	viewDocument = "document" // its pages
	viewMedia    = "media"
)

// rasterImage reports image tabs that have no text source to edit.
func rasterImage(t state.OpenFileTab) bool {
	return t.Kind == protocol.FileKindImage && !strings.EqualFold(filepath.Ext(t.Path), ".svg")
}

// activeView picks the surface for the active tab.
func activeView(app *state.AppState) string {
	t, ok := app.ActiveOpenFileTab()
	if !ok {
		return viewSource
	}
	if (runtime.GOOS == "darwin" || runtime.GOOS == "windows" || runtime.GOOS == "linux") && strings.EqualFold(filepath.Ext(t.Path), ".glb") {
		return viewModel
	}
	if rasterImage(t) {
		return viewImage
	}
	if t.Office() {
		if documentViews && app.FileViewer(t.Path, t.Kind) == state.FileViewerPreview {
			return viewDocument
		}
		return viewOffice
	}
	if state.MediaKind(t.Path) != "" {
		return viewMedia
	}
	if t.Binary {
		return viewBinary
	}
	pk := state.PreviewKind(t.Path, t.Kind)
	if pk != "" && app.FileViewer(t.Path, t.Kind) == state.FileViewerPreview {
		return pk
	}
	return viewSource
}

// documentOpen reports whether the pages of a PDF or an Office document show, which have a search of their own (tracked).
func documentOpen(app *state.AppState) bool {
	if !documentViews {
		return false
	}
	view := activeView(app)
	return view == viewDocument || view == viewMedia && state.MediaKind(app.OpenFilePath.Get()) == state.MediaPDF
}

// twoViewers reports whether t can be shown rendered and as its source, or for an Office document as pages and in its editor.
func twoViewers(t state.OpenFileTab) bool {
	if t.Office() {
		return documentViews
	}
	return !t.Binary && !rasterImage(t) && state.PreviewKind(t.Path, t.Kind) != ""
}

// editorViewerToggle switches between the rendered preview and the source of files that have both, or the pages and the editor of an Office document; the choice is remembered per extension.
func editorViewerToggle(cx *core.Scope, app *state.AppState) core.Node {
	hasBoth := func() bool {
		t, ok := app.ActiveOpenFileTab()
		return ok && twoViewers(t)
	}
	return core.Show{
		When: hasBoth,
		Then: func(cx *core.Scope) core.Node {
			viewer := func() string {
				t, _ := app.ActiveOpenFileTab()
				return app.FileViewer(t.Path, t.Kind)
			}
			set := func(v string) {
				if p := app.OpenFilePath.GetUntracked(); p != "" {
					app.SetFileViewer(p, v)
				}
			}
			return core.View{
				TestID: "editor-viewer-toggle",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
				Children: []core.Node{
					motion.IconButton{
						TestID:    "editor-view-preview",
						Icon:      lucide.Eye,
						Size:      26,
						Selected:  func() bool { return viewer() == state.FileViewerPreview },
						LabelFunc: func() string { return locales.EditorViewPreview(cx) },
						OnPress:   func() { set(state.FileViewerPreview) },
					},
					motion.IconButton{
						TestID: "editor-view-source",
						Icon: func() *core.SVG {
							if officeOpen(app) {
								return lucide.Pencil()
							}
							return lucide.CodeXml()
						},
						Size:     26,
						Selected: func() bool { return viewer() == state.FileViewerSource },
						LabelFunc: func() string {
							if officeOpen(app) {
								return locales.EditorViewEdit(cx)
							}
							return locales.EditorViewSource(cx)
						},
						OnPress: func() { set(state.FileViewerSource) },
					},
				},
			}
		},
	}
}

// editorOfflineBanner says the active tab shows the copy kept from the last time the file was viewed, while its host is unreachable (Alma's viewed files cached offline).
func editorOfflineBanner(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	offlineAt := func() time.Time {
		if t, ok := app.ActiveOpenFileTab(); ok {
			return t.OfflineAt
		}
		return time.Time{}
	}
	return core.Show{
		When: func() bool { return !offlineAt().IsZero() },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "editor-offline-banner",
				Role:   core.RoleStatus,
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
					Padding:    core.Symmetric(6, 12),
					Borders:    core.Edges{Bottom: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					theme.Icon(lucide.CloudOff, 14, colors.Muted),
					theme.Textf(func() string { return locales.EditorOfflineCopy(cx, offlineCopyTime(cx, offlineAt(), cx.WallTime())) }, 12, ui.Medium, colors.Muted),
				},
			}
		},
	}
}

// offlineCopyTime names when an offline copy was fetched: a clock time today, else its date and time.
func offlineCopyTime(cx *core.Scope, at, now time.Time) string {
	at = at.In(now.Location())
	clock := at.Format("15:04")
	y, m, d := at.Date()
	if ny, nm, nd := now.Date(); y == ny && m == nm && d == nd {
		return clock
	}
	return locales.InboxWakeDate(cx, fmt.Sprint(int(m)), fmt.Sprint(d), clock)
}

// editorConflictBanner warns that the open file changed or was deleted on disk (Paseo FileConflictAlert). A changed file offers Overwrite and Reload; a deleted file keeps the open copy, which Save writes back.
func editorConflictBanner(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	diskState := func() string {
		t, ok := app.ActiveOpenFileTab()
		if !ok {
			return ""
		}
		return t.DiskState
	}
	return core.Show{
		When: func() bool { return diskState() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "editor-conflict-banner",
				Role:   core.RoleAlert,
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Wrap:       core.Wrap,
					Gap:        10,
					Padding:    core.Symmetric(8, 12),
					Borders:    core.Edges{Bottom: 1},
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Surface(), BorderColors: core.EdgeColors{Bottom: theme.StatusWarning(cx.Dark())}}
				},
				Children: []core.Node{
					theme.Icon(lucide.TriangleAlert, 15, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(160), Gap: 2},
						Children: []core.Node{
							theme.Textf(func() string {
								if diskState() == state.DiskDeleted {
									return locales.FileDeletedOnDisk(cx)
								}
								return locales.FileChangedOnDisk(cx)
							}, 12.5, ui.Medium, colors.Text),
							theme.Textf(func() string {
								if diskState() == state.DiskDeleted {
									return locales.FilePreservedDescription(cx)
								}
								return locales.FileConflictDescription(cx)
							}, 11.5, ui.Regular, colors.Muted),
						},
					},
					core.Show{
						When: func() bool { return diskState() == state.DiskChanged },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									motion.Action{
										TestID:   "editor-conflict-overwrite",
										TextFunc: func() string { return locales.FileOverwrite(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.OverwriteOpenFile(app.OpenFilePath.GetUntracked()) },
									},
									motion.Action{
										TestID:   "editor-conflict-reload",
										TextFunc: func() string { return locales.FileReload(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.ReloadOpenFile(app.OpenFilePath.GetUntracked()) },
									},
								},
							}
						},
					},
				},
			}
		},
	}
}

// Remount only when the file or its source changes, not on unrelated workspace updates.
func editorModel(cx *core.Scope, app *state.AppState) core.Node {
	type source struct {
		client              *client.Client
		cwd, path, revision string
		size                int64
	}
	file := core.NewMemo(cx, func() source {
		tab, ok := app.ActiveOpenFileTab()
		ws := app.SelectedWorkspace()
		if !ok || ws == nil {
			return source{}
		}
		return source{app.Client(), ws.Cwd, tab.Path, tab.Revision, tab.Size}
	})
	return core.Dynamic(func(sc *core.Scope) core.Node {
		src := file.Get()
		if src.size > protocol.MaxFileDownloadBytes {
			return modelview.Status(sc, locales.ModelWorkspaceLimit(sc))
		}
		return modelview.View(sc, func(ctx context.Context) ([]byte, error) {
			if src.client == nil {
				return nil, errors.New("workspace unavailable")
			}
			return src.client.DownloadFile(ctx, src.cwd, src.path)
		})
	})
}

// editorSurface renders the active tab with its viewer. With quotes, text selected in a source or a Markdown document can go to the composer; only the phone's page is without. outline is that of a Markdown document, which stands beside it unless the page is a phone's. With find, the source shows its matches.
func editorSurface(cx *core.Scope, app *state.AppState, outline *documentOutline, quotes bool, find *editorFind) core.Node {
	colors := ui.ColorsOf(cx)
	fill := core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}
	view := core.NewMemo(cx, func() string { return activeView(app) })
	notice := func(cx *core.Scope, testID string, icon func() *core.SVG, text func() string) core.Node {
		return core.View{
			TestID: testID,
			Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.All(24)},
			Children: []core.Node{
				theme.Icon(icon, 24, colors.Muted),
				theme.Textf(text, 13, ui.Regular, colors.Muted),
			},
		}
	}
	activeContent := func() string {
		t, _ := app.ActiveOpenFileTab()
		return t.Content
	}
	activePath := func() string {
		t, _ := app.ActiveOpenFileTab()
		return t.Path
	}
	file := core.NewMemo(cx, app.EditorFile)
	documentLink := func(url string) chatview.Link {
		return chatview.ClassifyDocumentLink(url, activePath(), workspaceRoot(app))
	}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		switch view.Get() {
		case viewModel:
			return editorModel(cx, app)
		case viewOffice:
			return editorOffice(cx, app, false, !quotes)
		case viewDocument:
			return editorOffice(cx, app, true, !quotes)
		case viewTable:
			return editorTable(cx, app)
		case viewMedia:
			return editorMedia(cx, app, !quotes)
		case viewMarkdown:
			var selected func(core.TextSelection)
			var quote core.Node = core.Group{}
			if quotes {
				selection := core.NewSignalFunc(cx, core.TextSelection{}, nil)
				selected = selection.Set
				cx.Effect(func() {
					app.OpenFilePath.Get()
					selection.Set(core.TextSelection{})
				})
				quote = quoteSelectionButton(cx, selection, func(text string) { app.QuoteOpenFile(text, 0) })
			}
			// Another document starts at its first section.
			cx.Effect(func() {
				app.OpenFilePath.Get()
				outline.current.Set("")
			})
			document := core.Scroll{
				TestID:   "editor-markdown-preview",
				Ref:      outline.scroll,
				Style:    fill,
				OnScroll: outline.follow,
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.Symmetric(16, 24), MaxWidth: core.Pt(860)},
						Children: []core.Node{core.View{Style: core.Style{Position: core.Relative}, Children: []core.Node{
							ui.TextView{
								TestID:          "editor-markdown-text",
								MarkdownFunc:    activeContent,
								StyleOf:         theme.CodeText(app),
								Selectable:      true,
								OnTextSelection: selected,
								Headings:        outline.headings,
								OnLinkPress: func(e textview.LinkPressEvent) {
									if anchor, ok := strings.CutPrefix(e.URL, "#"); ok {
										outline.open(anchor)
										return
									}
									openLink(app, documentLink(e.URL))
								},
								LinkMenu: referenceLinkMenu(cx, app, documentLink),
								RenderImage: func(cx *core.Scope, img textview.Image) core.Node {
									return documentImage(cx, app, core.Untracked(cx, activePath), img)
								},
							},
							quote,
						}}},
					},
				},
			}
			if cx.Env().Idiom() == core.IdiomPhone {
				return document
			}
			return outline.beside(cx, document)
		case viewHTML:
			return core.Show{
				When: func() bool { return cx.Env().HasWebView() },
				Then: func(cx *core.Scope) core.Node {
					// Scripts are off and the session is incognito, as Paseo sandboxes HTML previews with a restrictive CSP.
					return core.WebView{
						TestID:       "editor-html-preview",
						NoJavaScript: true,
						Incognito:    true,
						SourceFunc:   func() core.WebSource { return core.WebSource{HTML: activeContent()} },
						Style:        core.Style{Background: pageCanvas, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return notice(cx, "editor-html-preview", lucide.Globe, func() string { return locales.EditorWebPreviewUnavailable(cx) })
				},
			}
		case viewImage:
			return core.View{
				TestID: "editor-image-preview",
				Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Padding: core.All(16), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset()}
				},
				Children: []core.Node{
					core.Image{
						SourceFunc: func() core.ImageSource {
							t, _ := app.ActiveOpenFileTab()
							return core.ImageSource{Data: t.Data}
						},
						ResizeMode: core.Contain,
						LabelFunc:  func() string { return filepath.Base(app.OpenFilePath.Get()) },
						Style:      core.Style{Width: core.Pct(100), Height: core.Pct(100)},
					},
				},
			}
		case viewBinary:
			return notice(cx, "editor-binary-notice", lucide.FileX, func() string { return locales.EditorBinaryFile(cx) })
		default:
			// Each file has an editor of its own: undo in one would take back what was typed in another.
			return sourceEditor(cx, app, file.Get(), fill, quotes, find)
		}
	})
}
