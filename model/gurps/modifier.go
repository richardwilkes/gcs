// Copyright (c) 1998-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package gurps

import (
	"fmt"
	"maps"
	"strings"

	"github.com/richardwilkes/gcs/v5/model/gurps/enums/display"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/srcstate"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/tid"
	"github.com/richardwilkes/toolbox/v2/xreflect"
)

// assertModifiableNode is used at compile time to check a *constraint*.
func assertModifiableNode[T ModifiableNode[T, M], M ModifierNode[M, T]]() {}

// ModifiableNode is a Node constraint, narrowed for the Modifiable interface.
type ModifiableNode[T ModifiableNode[T, M], M ModifierNode[M, T]] interface {
	Node[T]
	Modifiable[T, M]
}

// Modifiable is an interface for a type designed to have a matching Modifier.
type Modifiable[T Modifiable[T, M], M Modifier[M, T]] interface {
	ModifierList() []M
	SetModifiers([]M)
	AddModifiers(...M)
}

// CanTakeModifiers returns true if modifiers may be attached to the node. A template choice container can't take them,
// since it dissolves into the options chosen from it, so modifiers attached to it would only change the cost of those
// options on the template, and its editor offers no way to remove them. An equipment group can't either: it only
// organizes what it holds, so it keeps nothing of its own, modifiers included (see Equipment.ClearUnusedFieldsForType).
// Nor can an item a grant put on a sheet, since its grant decides what it has.
func CanTakeModifiers[T Node[T]](node T) bool {
	if xreflect.IsNil(node) || IsTemplateChoiceContainer(node) || IsGranted(node) {
		return false
	}
	if eqp, ok := any(node).(*Equipment); ok {
		return !eqp.IsGroup()
	}
	return true
}

// GeneralModifier is used for common access to modifiers.
type GeneralModifier interface {
	Container() bool
	Depth() int
	NameWithReplacements() string
	FullDescription() string
	NotesDescription() string
	ShowsInTitle() bool
	FullCostDescription() string
	Enabled() bool
	Disableable
}

// assertModifierNode is used at compile time to check a *constraint*.
func assertModifierNode[M ModifierNode[M, T], T ModifiableNode[T, M]]() {}

// ModifierNode is a Node constraint, narrowed for the Modifier interface.
type ModifierNode[M ModifierNode[M, T], T ModifiableNode[T, M]] interface {
	Node[M]
	Modifier[M, T]
}

// Modifier is an interface for a type designed to have a matching Modifiable.
type Modifier[M Modifier[M, T], T Modifiable[T, M]] interface {
	Target() T
	SetTarget(T) M
	GeneralModifier
	// fillWithNameableKeysEvenIfDisabled is FillWithNameableKeys without the enabled check.
	fillWithNameableKeysEvenIfDisabled(m, existing map[string]string)
	// enabledVariant returns the modifier, or an enabled shallow copy of it when it is disabled.
	enabledVariant() M
}

// AttachModifiers points each of the modifiers at the target and gives them the target's data owner.
func AttachModifiers[T ModifiableNode[T, M], M ModifierNode[M, T], S ~[]M](target T, modifiers S) {
	owner := target.DataOwner()
	for _, m := range modifiers {
		m.SetDataOwner(owner)
		m.SetTarget(target)
	}
}

// activeModifierFor returns the first enabled, non-container modifier whose name matches (case-insensitive), or the
// zero value if there is none.
func activeModifierFor[M ModifierNode[M, T], T ModifiableNode[T, M], S ~[]M](modifiers S, name string) M {
	var found M
	Traverse(func(mod M) bool {
		if strings.EqualFold(mod.NameWithReplacements(), name) {
			found = mod
			return true
		}
		return false
	}, true, true, modifiers...)
	return found
}

// appendModifierWeapons appends the weapons of the enabled, non-container modifiers, at any depth, to list, which must
// not share its backing array with anything that is to be left alone.
func appendModifierWeapons[M ModifierNode[M, T], T ModifiableNode[T, M], S ~[]M](list []*Weapon, modifiers S, weapons func(M) []*Weapon) []*Weapon {
	Traverse(func(mod M) bool {
		list = append(list, weapons(mod)...)
		return false
	}, true, true, modifiers...)
	return list
}

// modifierDescriptions returns the notes descriptions of the enabled, non-container modifiers that appear in their
// owner's notes, separated by "; ".
func modifierDescriptions[M ModifierNode[M, T], T ModifiableNode[T, M], S ~[]M](modifiers S) string {
	var buffer strings.Builder
	Traverse(func(mod M) bool {
		desc := mod.NotesDescription()
		if desc == "" {
			return false
		}
		if buffer.Len() != 0 {
			buffer.WriteString("; ")
		}
		buffer.WriteString(desc)
		return false
	}, true, true, modifiers...)
	return buffer.String()
}

// appendModifierNotesScriptErrors appends what stops the scripts in the notes of the enabled, non-container modifiers,
// at any depth, that include accepts, or of all of them when it is nil, from producing a result, each line led by the
// name of its modifier. An owner's row reports them all, since it names every modifier in effect on it, even one whose
// notes it leaves out (see HideNotes). Like AnyEnabledNonContainerModifier, it is a plain recursion rather than a
// Traverse call, since it runs from CellData.
func appendModifierNotesScriptErrors[M interface {
	ModifierNode[M, T]
	LocalNotesScriptError() string
}, T ModifiableNode[T, M], S ~[]M](lines []string, modifiers S, include func(M) bool) []string {
	for _, mod := range modifiers {
		if !mod.Enabled() {
			continue
		}
		if !mod.Container() && (include == nil || include(mod)) {
			if problem := mod.LocalNotesScriptError(); problem != "" {
				lines = appendScriptError(lines, fmt.Sprintf(i18n.Text("Notes of the %s modifier"),
					mod.NameWithReplacements()), problem)
			}
		}
		if mod.HasChildren() {
			lines = appendModifierNotesScriptErrors(lines, mod.NodeChildren(), include)
		}
	}
	return lines
}

// fillWithModifierNameableKeys adds the nameable keys of the enabled modifiers, containers included, to m.
func fillWithModifierNameableKeys[M ModifierNode[M, T], T ModifiableNode[T, M], S ~[]M](modifiers S, m, existing map[string]string) {
	Traverse(func(mod M) bool {
		mod.FillWithNameableKeys(m, existing)
		return false
	}, true, false, modifiers...)
}

// ownerNameableReplacements returns the replacements a trait or piece of equipment should hold after applying m, the
// answers for the keys it has in use: those answers, reduced to the keys in use, plus whatever it already holds for
// keys only its disabled modifiers use, since those are wanted again when such a modifier is re-enabled. Anything else
// held for a key no longer in use is dropped. Returns nil when there is nothing to hold.
func ownerNameableReplacements[T ModifiableNode[T, M], M ModifierNode[M, T]](owner T, existing, m map[string]string) map[string]string {
	inUse := make(map[string]string)
	owner.FillWithNameableKeys(inUse, nil)
	result := nameable.Reduce(inUse, m)
	if len(existing) == 0 {
		return result
	}
	all := make(map[string]string)
	Traverse(func(mod M) bool {
		mod.fillWithNameableKeysEvenIfDisabled(all, existing)
		return false
	}, false, false, owner.ModifierList()...)
	for k := range all {
		if _, used := inUse[k]; used {
			continue
		}
		if v, held := existing[k]; held {
			if result == nil {
				result = make(map[string]string)
			}
			result[k] = v
		}
	}
	return result
}

// mergeReplacements folds src into dst, keeping whatever value dst already holds for a key, and returns the result. A
// nil dst takes a copy of src rather than src itself, so that the result never shares storage with src.
func mergeReplacements[M ~map[string]string](dst, src M) M {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		return maps.Clone(src)
	}
	for k, v := range src {
		if _, exists := dst[k]; !exists {
			dst[k] = v
		}
	}
	return dst
}

// modifierNameableReplacements returns the replacements a modifier's target should hold after applying m, the answers
// for the modifier's own keys. A modifier keeps no replacements of its own, so the answers are merged into a copy of
// what the target holds rather than replacing it: an answer overrides the target's value, a key left at nameable.Unset
// keeps it, and a key of the modifier's missing from m (a substitution the user cleared) is removed. Everything else
// the target holds is kept, including answers for disabled modifiers. Returns nil when there is nothing to hold.
func modifierNameableReplacements(existing map[string]string, modifier nameable.Filler, m map[string]string) map[string]string {
	merged := maps.Clone(existing)
	if merged == nil {
		merged = make(map[string]string, len(m))
	}
	for k, v := range m {
		if v != nameable.Unset {
			merged[k] = v
		}
	}
	own := make(map[string]string)
	modifier.FillWithNameableKeys(own, nil)
	for k := range own {
		if _, answered := m[k]; !answered {
			delete(merged, k)
		}
	}
	if len(merged) == 0 {
		return nil
	}
	return merged
}

// applyOwnerReplacements applies the nameable replacements of the trait or equipment that owns a modifier to s. A
// modifier without an owner returns s untouched, markers and all. That is deliberately not the same as calling
// nameable.Apply with a nil map, which would render any unresolved markers in their compact form and so change what
// an unattached modifier (in a library file editor, for example) displays. links are the owner's links for the
// modifier's codes.
func applyOwnerReplacements[T any, PT interface {
	*T
	nameable.Accesser
}](s string, owner PT, links map[string]string) string {
	if owner == nil {
		return s
	}
	return nameable.ApplyLinked(s, owner.NameableReplacements(), links)
}

// ownerScriptField returns the script field that shows s, whose scripts run in what applyOwnerReplacements makes of it.
func ownerScriptField[T any, PT interface {
	*T
	nameable.Accesser
}](s string, owner PT, links map[string]string) *scriptField {
	if owner == nil {
		return nil
	}
	return &scriptField{shown: s, replacements: owner.NameableReplacements(), links: links}
}

// linkedReplacements returns the replacements as a modifier with the links sees them: each of its linked codes takes
// the value of the owner's code it is linked to. Returns replacements itself when there are no links.
func linkedReplacements(replacements, links map[string]string) map[string]string {
	if len(links) == 0 {
		return replacements
	}
	view := maps.Clone(replacements)
	if view == nil {
		view = make(map[string]string, len(links))
	}
	for code, target := range links {
		if v, ok := replacements[target]; ok {
			view[code] = v
		} else {
			delete(view, code)
		}
	}
	return view
}

// addLinkedNameableKeys adds the keys found in a modifier to m, each linked one under the owner's code it is linked to,
// so that it is asked about, and answered, as that code. found is m itself when there are no links.
func addLinkedNameableKeys(m, found, links map[string]string) {
	if len(links) == 0 {
		return
	}
	for code, v := range found {
		if target, ok := links[code]; ok {
			code = target
		}
		if _, exists := m[code]; !exists {
			m[code] = v
		}
	}
}

// cloneNameableLinks returns a copy of an owner's nameable links for the copies of its modifiers, keyed by the IDs of
// the copies, which differ from the originals' when they were cloned as a new reference or a duplicate. Links for a
// modifier that is no longer there are dropped, as is a link of a code to itself, which means the same as none and is
// what renaming the owner's code to the modifier's in the editor leaves behind.
func cloneNameableLinks[M Node[M], S ~[]M](links map[tid.TID]map[string]string, from, to S) map[tid.TID]map[string]string {
	if len(links) == 0 {
		return nil
	}
	var result map[tid.TID]map[string]string
	var walk func(from, to []M)
	walk = func(from, to []M) {
		for i := range min(len(from), len(to)) {
			if one, ok := links[from[i].ID()]; ok {
				one = maps.Clone(one)
				for code, target := range one {
					if code == target {
						delete(one, code)
					}
				}
				if len(one) != 0 {
					if result == nil {
						result = make(map[tid.TID]map[string]string)
					}
					result[to[i].ID()] = one
				}
			}
			walk(from[i].NodeChildren(), to[i].NodeChildren())
		}
	}
	walk(from, to)
	return result
}

// modifierSecondaryText returns the "secondary" text for a modifier: its resolved local notes, provided the sheet
// settings say notes are shown in the way optionChecker asks about (inline or as a tooltip).
func modifierSecondaryText[T interface {
	Node[T]
	ResolveLocalNotes() string
}](node T, optionChecker func(display.Option) bool) string {
	if !optionChecker(SheetSettingsFor(EntityFromNode(node)).NotesDisplay) {
		return ""
	}
	return node.ResolveLocalNotes()
}

// syncFromSource hands the library's copy of the node to apply when the node has drifted from it (see MatchSource).
func syncFromSource[T Node[T]](node T, apply func(source T)) {
	if state, data := MatchSource(node); state == srcstate.Mismatched {
		if source, ok := data.(T); ok {
			apply(source)
		}
	}
}
