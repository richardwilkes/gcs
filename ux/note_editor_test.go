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
	"testing"

	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/ux/uxtest"
	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/unison"
)

// TestNoteEditorNotesFieldFitsThePrototypeInItsFont verifies that the notes field, which draws in the monospaced font
// rather than the one addScriptField measured its minimum width in, is wide enough for the script prototype in that
// font.
func TestNoteEditorNotesFieldFitsThePrototypeInItsFont(t *testing.T) {
	c := check.New(t)
	_, content := buildEditorContent(nil, gurps.NewNote(nil, nil, false), initNoteEditor)
	var field *StringField
	content.HasInSelfOrDescendants(func(p *unison.Panel) bool {
		if holder, ok := p.Self.(scriptFieldHolder); ok {
			field = holder.scriptField()
			return true
		}
		return false
	})
	if field == nil {
		t.Fatal("the note editor must have a script field")
	}
	c.Equal(unison.NewText(scriptWidthPrototype, &unison.TextDecoration{Font: field.Font}).Width(),
		field.MinimumTextWidth, "the field is wide enough for the prototype in the font it draws in")
}

// TestNoteEditorPreviewResolvesAsTheSheetDoes verifies that the Markdown preview shows what the sheet shows for the
// note: its text with the substitutions made and the scripts run as the note, under its parent, as the editor opens,
// as the notes are edited and as Set Substitutions changes the substitutions.
func TestNoteEditorPreviewResolvesAsTheSheetDoes(t *testing.T) {
	c := check.New(t)
	parent := gurps.NewNote(nil, nil, true)
	note := gurps.NewNote(nil, parent, false)
	parent.Children = []*gurps.Note{note}
	note.Replacements = map[string]string{"thing": "Sword"}
	note.MarkDown = "@thing@ <script>self.parent.id</script>"
	e, content := buildEditorContent(nil, note, initNoteEditor)
	markdown, hasPreview := uxtest.FirstPanelOfType[*unison.Markdown](content)
	holder, hasField := uxtest.FirstPanelOfType[scriptFieldHolder](content)
	if !hasPreview || !hasField {
		t.Fatal("the note editor must have a script field and a preview")
	}
	c.Equal("Sword "+string(parent.ID()), string(markdown.ContentBytes()), "as the editor opens")
	holder.scriptField().SetText("@thing@ <script>self.parent.container</script>")
	c.Equal("Sword true", string(markdown.ContentBytes()), "as the notes are edited")
	// What Set Substitutions does once the new substitutions have been entered.
	e.editorData.SetNameableReplacements(map[string]string{"thing": "Shield"})
	e.Rebuild(false)
	c.Equal("Shield true", string(markdown.ContentBytes()), "as the substitutions are set")
}
