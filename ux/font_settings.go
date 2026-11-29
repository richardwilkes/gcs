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
	"io/fs"
	"slices"

	"github.com/richardwilkes/gcs/v5/model/fonts"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/ux/svg"
	"github.com/richardwilkes/toolbox/v2/geom"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/unison"
	"github.com/richardwilkes/unison/enums/align"
)

type fontSettingsDockable struct {
	SettingsDockable
	content    *unison.Panel
	fontPanels []*unison.FontPanel
}

// ShowFontSettings shows the Font settings.
func ShowFontSettings() {
	if ActivateDockableOfType[*fontSettingsDockable](nil) {
		return
	}
	d := &fontSettingsDockable{}
	d.initSettings(d, &settingsSpec{
		title:       i18n.Text("Fonts"),
		ext:         gurps.FontSettingsExt,
		loader:      d.load,
		saver:       d.save,
		resetter:    d.reset,
		initContent: d.initContent,
	})
}

func (d *fontSettingsDockable) initContent(content *unison.Panel) {
	d.content = initSettingsContent(content, 3)
	for i, one := range fonts.CurrentFonts() {
		label := NewFieldTrailingLabel(one.Title, false)
		d.content.AddChild(label)
		fp := d.createFontPanel(i)
		// The font panel names its own controls only by what they set, such as "Font Size", so the group they sit in is
		// what says which font they set.
		fp.Accessibility.LabeledBy = label
		d.fontPanels = append(d.fontPanels, fp)
		d.createResetField(i, fp)
	}
	notice := unison.NewLabel()
	notice.Font = unison.SystemFont
	notice.SetTitle(i18n.Text("Changing fonts usually requires restarting the app to see content laid out correctly."))
	notice.SetBorder(unison.NewEmptyBorder(geom.Insets{Top: unison.StdVSpacing * 2}))
	notice.SetLayoutData(&unison.FlexLayoutData{
		HSpan:  3,
		VSpan:  1,
		HAlign: align.Middle,
		VAlign: align.Middle,
	})
	d.content.AddChild(notice)
}

func (d *fontSettingsDockable) createFontPanel(index int) *unison.FontPanel {
	fp := unison.NewFontPanel()
	fp.SetFontDescriptor(fonts.CurrentFonts()[index].Font.Descriptor())
	fp.FontModifiedCallback = func(fd unison.FontDescriptor) {
		d.applyFont(index, fd)
	}
	d.content.AddChild(fp)
	return fp
}

func (d *fontSettingsDockable) createResetField(index int, fp *unison.FontPanel) {
	b := unison.NewSVGButton(svg.Reset)
	b.Tooltip = newWrappedTooltip(i18n.Text("Reset this font"))
	b.ClickCallback = func() {
		if unison.QuestionDialog(i18n.Text("Are you sure you want to reset %s?",
			fonts.CurrentFonts()[index].Title), "") == unison.ModalResponseOK {
			for _, v := range fonts.FactoryFonts() {
				if v.ID != fonts.CurrentFonts()[index].ID {
					continue
				}
				fp.SetFontDescriptor(v.Font.Descriptor())
				break
			}
		}
	}
	b.SetLayoutData(&unison.FlexLayoutData{
		HAlign: align.Middle,
		VAlign: align.Middle,
	})
	d.content.AddChild(b)
}

func (d *fontSettingsDockable) reset() {
	g := gurps.GlobalSettings()
	g.Fonts.Reset()
	g.Fonts.MakeCurrent()
	d.sync()
}

func (d *fontSettingsDockable) sync() {
	changed := false
	for i, fp := range d.fontPanels {
		saved := fp.FontModifiedCallback
		fp.FontModifiedCallback = func(_ unison.FontDescriptor) { changed = true }
		fp.SetFontDescriptor(fonts.CurrentFonts()[i].Font.Descriptor())
		fp.FontModifiedCallback = saved
	}
	if changed {
		// The cell panels, the widths memoized for the page reference columns, the markdown views and the minimum
		// widths of the fields were measured with the old fonts.
		invalidateDisplayData()
		invalidateCellPanels()
		rebuildMarkdownViews()
		remeasureMinimumTextWidths()
		unison.ThemeChanged()
	}
}

func (d *fontSettingsDockable) applyFont(index int, fd unison.FontDescriptor) {
	f := fonts.CurrentFonts()[index].Font
	if f.Descriptor() != fd {
		f.Font = fd.Font()
		// The cell panels, the widths memoized for the page reference columns, the markdown views and the minimum
		// widths of the fields were measured with the old fonts.
		invalidateDisplayData()
		invalidateCellPanels()
		rebuildMarkdownViews()
		remeasureMinimumTextWidths()
		unison.ThemeChanged()
	}
}

// minimumTextWidthKey is the client data key of the function that sets a field's MinimumTextWidth; see
// measureMinimumTextWidth.
const minimumTextWidthKey = "minimum_text_width"

// measureMinimumTextWidth calls measure, which sets the field's MinimumTextWidth, and keeps it so that
// remeasureMinimumTextWidths can call it again after a change of fonts.
func measureMinimumTextWidth(field *unison.Field, measure func()) {
	field.ClientData()[minimumTextWidthKey] = measure
	measure()
}

// setMinimumTextWidthUsing calls the field's SetMinimumTextWidthUsing with the candidates, now and after each change of
// fonts; see measureMinimumTextWidth.
func setMinimumTextWidthUsing(field *unison.Field, candidates ...string) {
	candidates = slices.Clone(candidates)
	measureMinimumTextWidth(field, func() { field.SetMinimumTextWidthUsing(candidates...) })
}

// remeasureMinimumTextWidths measures the MinimumTextWidth of each field sized by measureMinimumTextWidth, within a
// window or a dockable awaiting one, again in the font it now draws in, and marks the field for layout.
func remeasureMinimumTextWidths() {
	var walk func(p *unison.Panel)
	walk = func(p *unison.Panel) {
		// Only a field has a MinimumTextWidth, so the client data of other panels is left unallocated.
		if _, isField := p.Self.(interface{ SetMinimumTextWidthUsing(...string) }); isField {
			if measure, ok := p.ClientData()[minimumTextWidthKey].(func()); ok {
				measure()
				p.MarkForLayoutRecursivelyUpward()
			}
		}
		for _, child := range p.Children() {
			walk(child)
		}
	}
	for _, wnd := range unison.Windows() {
		walk(wnd.Content())
	}
	for _, d := range dockablesAwaitingWindows {
		walk(d.AsPanel())
	}
}

// rebuildMarkdownViews builds the document of each markdown within an open dockable or the About box afresh, along with
// that of a markdown file being edited, which is not shown then, since its text was broken into lines and measured with
// the fonts of the time it was built. The About box, which cannot be resized, is fitted to its content again.
func rebuildMarkdownViews() {
	rebuilt := make(map[*unison.Markdown]bool)
	rebuild := func(markdown *unison.Markdown) {
		if !rebuilt[markdown] {
			rebuilt[markdown] = true
			markdown.Rebuild()
			markdown.MarkForLayoutRecursivelyUpward()
		}
	}
	var walk func(p *unison.Panel)
	walk = func(p *unison.Panel) {
		if markdown, ok := p.Self.(*unison.Markdown); ok {
			rebuild(markdown)
			return
		}
		for _, child := range p.Children() {
			walk(child)
		}
	}
	for _, one := range AllDockables() {
		if d, ok := one.AsPanel().Self.(*MarkdownDockable); ok {
			rebuild(d.markdown)
		}
		walk(one.AsPanel())
	}
	if aboutWnd != nil {
		walk(aboutWnd.Content())
		aboutWnd.Pack()
	}
}

func (d *fontSettingsDockable) load(fileSystem fs.FS, filePath string) error {
	s, err := fonts.NewFromFS(fileSystem, filePath)
	if err != nil {
		return err
	}
	g := gurps.GlobalSettings()
	g.Fonts = *s
	g.Fonts.MakeCurrent()
	d.sync()
	return nil
}

func (d *fontSettingsDockable) save(filePath string) error {
	g := gurps.GlobalSettings()
	g.Fonts.CaptureCurrent() // The font panels edit the live fonts, so pull those edits in before exporting them.
	return g.Fonts.Save(filePath)
}
