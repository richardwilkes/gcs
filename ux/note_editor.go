// Copyright (c) 1998-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package ux

import (
	"github.com/richardwilkes/gcs/v5/model/fonts"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/ux/svg"
	"github.com/richardwilkes/toolbox/v2/geom"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/unison"
	"github.com/richardwilkes/unison/enums/align"
)

// EditNote displays the editor for a note.
func EditNote(owner Rebuildable, note *gurps.Note) {
	displayEditor(owner, note, svg.GCSNotes, "md:User%20Guide/Notes", nil, initNoteEditor, nil)
}

func adjustMarkdownThemeForPage(markdown *unison.Markdown, baseFont unison.Font) {
	markdown.Font = baseFont
	markdown.HeadingFont[0] = &unison.DynamicFont{
		Resolver: func() unison.FontDescriptor { return unison.DeriveMarkdownHeadingFont(markdown.Font, 1) },
	}
	markdown.HeadingFont[1] = &unison.DynamicFont{
		Resolver: func() unison.FontDescriptor { return unison.DeriveMarkdownHeadingFont(markdown.Font, 2) },
	}
	markdown.HeadingFont[2] = &unison.DynamicFont{
		Resolver: func() unison.FontDescriptor { return unison.DeriveMarkdownHeadingFont(markdown.Font, 3) },
	}
	markdown.HeadingFont[3] = &unison.DynamicFont{
		Resolver: func() unison.FontDescriptor { return unison.DeriveMarkdownHeadingFont(markdown.Font, 4) },
	}
	markdown.HeadingFont[4] = &unison.DynamicFont{
		Resolver: func() unison.FontDescriptor { return unison.DeriveMarkdownHeadingFont(markdown.Font, 5) },
	}
	markdown.HeadingFont[5] = &unison.DynamicFont{
		Resolver: func() unison.FontDescriptor { return unison.DeriveMarkdownHeadingFont(markdown.Font, 6) },
	}
	markdown.CodeBlockFont = &unison.DynamicFont{
		Resolver: func() unison.FontDescriptor {
			fd := unison.MonospacedFont.Font.Descriptor()
			fd.Size = markdown.Font.Size()
			return fd
		},
	}
}

func initNoteEditor(e *editor[*gurps.Note, *gurps.NoteEditData], content *unison.Panel) func() {
	markdown := unison.NewMarkdown(true)
	markdown.ClientData()[WorkingDirKey] = WorkingDirProvider(e.owner)
	markdown.SetLayoutData(&unison.FlexLayoutData{
		HSpan:  2,
		HAlign: align.Fill,
		HGrab:  true,
	})
	adjustMarkdownThemeForPage(markdown, &unison.DynamicFont{
		Resolver: func() unison.FontDescriptor {
			fd := fonts.PageFieldPrimary.Descriptor()
			fd.Size = fonts.BaseMarkdown.Size()
			return fd
		},
	})

	labelText := i18n.Text("Notes")
	label := NewFieldLeadingLabel(labelText, false)
	label.SetLayoutData(&unison.FlexLayoutData{
		HAlign: align.End,
		VAlign: align.Start,
	})
	label.SetBorder(unison.NewEmptyBorder(geom.Insets{Top: 3}))
	content.AddChild(label)
	field := addScriptField(content, label, nil, "", labelText,
		i18n.Text("These notes will be interpreted as markdown and may also have scripts embedded in them by wrapping each script in <script>your script goes here</script> tags."),
		func() string { return e.editorData.MarkDown },
		func(value string) {
			e.editorData.MarkDown = value
			MarkModified(content)
		},
		func() string { return readApart(e.editedInPlace(), (*gurps.Note).TextScriptError) }, true)
	field.Font = &unison.DynamicFont{
		Resolver: func() unison.FontDescriptor {
			fd := unison.MonospacedFont.Font.Descriptor()
			fd.Size = unison.DefaultFieldTheme.Font.Size()
			return fd
		},
	}
	// addScriptField measured the minimum width in the default field font.
	field.SetMinimumTextWidthUsing(scriptWidthPrototype)

	addTagsLabelAndField(content, &e.editorData.Tags)
	addPreconfigurable(e, content)
	addPageRefLabelsAndFields(content, &e.editorData.PageRef, &e.editorData.PageRefHighlight, e.pageRefHighlight)

	content.AddChild(newNameablesPanel(&e.editorData.Nameables,
		func() map[string]int { return nameableUses([]string{e.editorData.MarkDown}, nil, nil, nil) }, nil, nil, nil,
		nil))

	label = unison.NewLabel()
	label.SetTitle(i18n.Text("Markdown Preview"))
	label.HAlign = align.Middle
	label.SetLayoutData(&unison.FlexLayoutData{
		HSpan:  2,
		HAlign: align.Fill,
		HGrab:  true,
	})
	label.SetBorder(
		unison.NewCompoundBorder(
			unison.NewLineBorder(unison.ThemeSurfaceEdge, geom.Size{}, geom.Insets{Bottom: 1}, false),
			unison.NewEmptyBorder(geom.Insets{Top: unison.StdVSpacing * 3}),
		),
	)
	content.AddChild(label)

	// A document is not named by the label before it the way a field is, so the preview is pointed at its heading
	// outright: on the platforms where a screen reader's cursor moves into a document, that is what it is announced as.
	markdown.Accessibility.LabeledBy = label
	markdown.SetContent(readApart(e.editedInPlace(), (*gurps.Note).String), 0)
	content.AddChild(markdown)
	// The preview resolves the note as the sheet does, embedded scripts included, so it is refreshed on every change to
	// the editor's data, such as Set Substitutions, not only on those to the notes, and on every change to the sheet.
	// The editor's MarkModified and SheetChanged, which call this, suppress the error logging that resolving a script
	// still being typed would produce.
	refresh := func() {
		markdown.SetContent(readApart(e.editedInPlace(), (*gurps.Note).String), 0)
		content.MarkForLayoutAndRedraw()
	}
	e.sheetChangedCallback = refresh
	return refresh
}
