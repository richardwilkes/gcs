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
	"fmt"
	"testing"

	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/dgroup"
	"github.com/richardwilkes/gcs/v5/ux/uxtest"
	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/unison"
	uncheck "github.com/richardwilkes/unison/enums/check"
)

// TestScriptFieldsStartWithTheLineNumbersSetting verifies that a script field, whether beside its label or in a script
// editor, starts out numbering its lines just when the setting says to, and sits in a panel that names it, which is how
// setShowScriptLineNumbers finds it.
func TestScriptFieldsStartWithTheLineNumbersSetting(t *testing.T) {
	for _, one := range []struct {
		name  string
		build func() (holder *unison.Panel, field *StringField)
	}{
		{
			name: "script field",
			build: func() (holder *unison.Panel, field *StringField) {
				field = addLabelAndScriptField(unison.NewPanel(), nil, "", "Script", "", func() string { return "" },
					func(string) {}, func() string { return "" }, false)
				holder = field.Parent()
				return holder, field
			},
		},
		{
			name: "script editor",
			build: func() (holder *unison.Panel, field *StringField) {
				e := newScriptEditor(func() string { return "" }, func(string) {}, &scriptEditorOptions{Title: "Script"})
				holder = e.AsPanel()
				field = e.field
				return holder, field
			},
		},
	} {
		for _, on := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s with the setting %v", one.name, on), func(t *testing.T) {
				c := check.New(t)
				uxtest.SwapForTest(t, &gurps.GlobalSettings().General.ShowScriptLineNumbers, on)
				holder, field := one.build()
				c.Equal(on, field.ShowLineNumbers(), "the field numbers its lines as the setting says")
				named, ok := holder.Self.(scriptFieldHolder)
				c.True(ok && named.scriptField() == field, "the field sits in a panel that names it")
			})
		}
	}
}

// lineNumbersToggles returns the line numbers toggles within the panel.
func lineNumbersToggles(p *unison.Panel) []*unison.Button {
	var toggles []*unison.Button
	p.HasInSelfOrDescendants(func(one *unison.Panel) bool {
		if b, ok := one.Self.(*unison.Button); ok && one.RefKey == lineNumbersToggleRefKey {
			toggles = append(toggles, b)
		}
		return false
	})
	return toggles
}

// TestScriptViewsHaveALineNumbersToggle verifies that the toolbar of each kind of view that can hold a script field
// has one line numbers toggle, and that the name generator editor, which shares the ancestry editor's toolbar but holds
// no script, has none.
func TestScriptViewsHaveALineNumbersToggle(t *testing.T) {
	for _, one := range []struct {
		name    string
		toolbar func() *unison.Panel
		toggles int
	}{
		{
			name: "item editor",
			toolbar: func() *unison.Panel {
				e, _ := buildEditorContent(nil, gurps.NewNote(nil, nil, false), initNoteEditor)
				return e.createToolbar("", nil).AsPanel()
			},
			toggles: 1,
		},
		{
			name: "attribute settings",
			toolbar: func() *unison.Panel {
				toolbar := NewToolbar()
				newAttributeSettingsDockable(nil, gurps.FactoryAttributeDefs()).addToStartToolbar(toolbar)
				return toolbar
			},
			toggles: 1,
		},
		{
			name: "ancestry editor",
			toolbar: func() *unison.Panel {
				toolbar := NewToolbar()
				newAncestryEditorDockable().addToStartToolbar(toolbar)
				return toolbar
			},
			toggles: 1,
		},
		{
			name: "name generator editor",
			toolbar: func() *unison.Panel {
				toolbar := NewToolbar()
				newNameGeneratorEditorDockable().addToStartToolbar(toolbar)
				return toolbar
			},
		},
	} {
		t.Run(one.name, func(t *testing.T) {
			check.New(t).Equal(one.toggles, len(lineNumbersToggles(one.toolbar())), "line numbers toggles in the toolbar")
		})
	}
}

// TestSetShowScriptLineNumbersReachesEveryOpenView verifies that clicking one view's line numbers toggle turns line
// numbers on in every script field of every open editor, including one in a tab hidden behind another and one in a
// window of its own, latches every toggle and checks the General Settings box, and that clearing the box turns them all
// off again.
func TestSetShowScriptLineNumbersReachesEveryOpenView(t *testing.T) {
	c := check.New(t)
	screen, _ := uxtest.StartHeadlessWorkspace(t, c)
	global := gurps.GlobalSettings()
	uxtest.SwapForTest(t, &global.General.ShowScriptLineNumbers, false)
	uxtest.SwapForTest(t, &global.OpenInWindow, []dgroup.Group{dgroup.SubEditors})
	sheet, ok := uxtest.OpenedByAction(t, screen, newCharacterSheetAction).(*Sheet)
	if !ok {
		t.Fatal("New Character Sheet must open a character sheet")
	}
	screen.Do(ShowGeneralSettings)
	settings := uxtest.SoleEditor[*generalSettingsDockable](t, screen, func(unison.Dockable) bool { return true })
	var hidden, shown unison.Dockable
	var inWindow *editor[*gurps.TraitModifier, *gurps.TraitModifierEditData]
	screen.Do(func() {
		entity := sheet.Entity()
		first := gurps.NewTrait(entity, nil, false)
		second := gurps.NewTrait(entity, nil, false)
		second.Modifiers = []*gurps.TraitModifier{gurps.NewTraitModifier(entity, nil, false)}
		entity.Traits = []*gurps.Trait{first, second}
		sheet.Rebuild(true)
		hidden = EditTrait(sheet, first)
		e := EditTrait(sheet, second)
		shown = e
		inWindow = EditTraitModifier(e, second.Modifiers[0])
		dc := unison.Ancestor[*unison.DockContainer](hidden)
		c.True(dc != nil && dc == unison.Ancestor[*unison.DockContainer](shown) && dc.CurrentDockable() != hidden,
			"precondition: one editor's tab is hidden behind the other's")
		c.True(inWindow.AsPanel().Window() != nil && inWindow.AsPanel().Window() != Workspace.Window,
			"precondition: the modifier's editor has a window of its own")
	})
	editors := []unison.Dockable{hidden, shown, inWindow}
	checkAll := func(on bool, after string) {
		t.Helper()
		screen.Do(func() {
			c.Equal(on, global.General.ShowScriptLineNumbers, "%s, the setting follows", after)
			c.Equal(uncheck.FromBool(on), settings.scriptLineNumbersBox.State, "%s, the settings box follows", after)
			for _, d := range editors {
				holders := 0
				d.AsPanel().HasInSelfOrDescendants(func(p *unison.Panel) bool {
					if holder, isHolder := p.Self.(scriptFieldHolder); isHolder {
						holders++
						c.Equal(on, holder.scriptField().ShowLineNumbers(), "%s, %s numbers its script lines", after,
							d.Title())
					}
					return false
				})
				c.True(holders != 0, "precondition: %s has script fields", d.Title())
				toggles := lineNumbersToggles(d.AsPanel())
				c.Equal(1, len(toggles), "precondition: %s has a line numbers toggle", d.Title())
				for _, b := range toggles {
					c.Equal(on, b.Group().Selected(b), "%s, %s latches its toggle", after, d.Title())
				}
			}
		})
	}

	var button *unison.Button
	var wnd *unison.Window
	screen.Do(func() {
		if toggles := lineNumbersToggles(inWindow.AsPanel()); len(toggles) != 0 {
			button = toggles[0]
		}
		wnd = inWindow.Window()
	})
	if button == nil {
		t.Fatal("the modifier's editor must have a line numbers toggle")
	}
	at := screen.PanelCenter(button)
	if screen.WindowAt(at) != wnd {
		t.Fatal("precondition: the modifier editor's window is in front where the toggle is")
	}
	screen.Click(at)
	checkAll(true, "after clicking a toggle")

	screen.Do(func() { clickCheckBox(settings.scriptLineNumbersBox, false) })
	checkAll(false, "after clearing the settings box")
}
