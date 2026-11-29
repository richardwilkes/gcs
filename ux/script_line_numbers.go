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
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/ux/svg"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/unison"
)

// lineNumbersToggleRefKey marks the toolbar button newLineNumbersToggle returns, so that setShowScriptLineNumbers can
// find it.
const lineNumbersToggleRefKey = "line_numbers_toggle"

// scriptFieldHolder is a panel holding a script field, whose line numbers follow the setting (see
// setShowScriptLineNumbers).
type scriptFieldHolder interface {
	scriptField() *StringField
}

// newLineNumbersToggle returns the latching toolbar button that shows or hides line numbers in every script field at
// once, latched to the current setting.
func newLineNumbersToggle() *unison.Button {
	b, g := newLatchingButton(svg.LineNumbers, i18n.Text("Show line numbers in script fields"),
		func() { setShowScriptLineNumbers(!gurps.GlobalSettings().General.ShowScriptLineNumbers) })
	b.RefKey = lineNumbersToggleRefKey
	setLatched(b, g, gurps.GlobalSettings().General.ShowScriptLineNumbers)
	return b
}

// setShowScriptLineNumbers sets whether script fields show line numbers and brings every script field, line numbers
// toggle and the General Settings checkbox in an open dockable into line. Fields built later read the setting
// themselves.
func setShowScriptLineNumbers(on bool) {
	gurps.GlobalSettings().General.ShowScriptLineNumbers = on
	for _, d := range AllDockables() {
		if settings, ok := d.AsPanel().Self.(*generalSettingsDockable); ok {
			// SetCheckBoxState leaves Sync no change to see, so the box's OnSet does not call back here.
			SetCheckBoxState(settings.scriptLineNumbersBox, on)
			continue
		}
		d.AsPanel().HasInSelfOrDescendants(func(p *unison.Panel) bool {
			if holder, ok := p.Self.(scriptFieldHolder); ok {
				if field := holder.scriptField(); field.ShowLineNumbers() != on {
					field.SetShowLineNumbers(on)
					// The numbers change the field's size, and unison lays out only the panels whose own NeedsLayout
					// flag is set.
					MarkForLayoutWithinDockable(field)
					field.MarkForRedraw()
				}
			} else if p.RefKey == lineNumbersToggleRefKey {
				// This also corrects the button clicked, which its click selected whatever the setting.
				if b, isButton := p.Self.(*unison.Button); isButton {
					setLatched(b, b.Group(), on)
				}
			}
			return false
		})
	}
}
