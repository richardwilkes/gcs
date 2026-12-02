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
	"encoding/json/jsontext"
	"encoding/json/v2"
	"hash"
	"io/fs"
	"maps"
	"slices"

	"github.com/richardwilkes/gcs/v5/model/gurps/enums/cell"
	"github.com/richardwilkes/gcs/v5/model/kinds"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/tid"
	"github.com/richardwilkes/toolbox/v2/xhash"
)

var (
	_ = assertNode[*Note]
	_ = assertEditorData[*NoteEditData]
)

// Columns that can be used with the note method .CellData()
const (
	NoteTextColumn = iota
	NoteTagsColumn
	NoteReferenceColumn
	NoteLibSrcColumn
)

// Note holds a note.
type Note struct {
	NoteData
	owner DataOwner
	// savedResolvedText is the resolved text recorded in the "calc" object of the file the note was loaded from. It is
	// only kept by a load that asks for it (see NewEntityFromFileWithSavedCalc) and only read by StringWithSavedCalc.
	savedResolvedText string
}

// NoteData holds the Note data that is written to disk.
type NoteData struct {
	SourcedID
	NoteEditData
	ThirdParty map[string]any `json:"third_party,omitempty"`
	Children   []*Note        `json:"children,omitempty"` // Only for containers
	parent     *Note
}

// NoteEditData holds the Note data that can be edited by the UI detail editor.
type NoteEditData struct {
	NoteSyncData
	Replacements map[string]string `json:"replacements,omitempty"`
	preconfigurable
}

// NoteSyncData holds the note sync data that is common to both containers and non-containers.
type NoteSyncData struct {
	MarkDown         string   `json:"markdown,omitzero"`
	PageRef          string   `json:"reference,omitzero"`
	PageRefHighlight string   `json:"reference_highlight,omitzero"`
	Tags             []string `json:"tags,omitempty"`
	nameablesSyncData
}

// NewNotesFromFile loads a Note list from a file.
func NewNotesFromFile(fileSystem fs.FS, filePath string) ([]*Note, error) {
	return loadRows[*Note](fileSystem, filePath, NoteListDataKind)
}

// NewNotesFromFileWithSavedCalc loads a Note list from a file, keeping the resolved text that the file's "calc" objects
// record (see StringWithSavedCalc), so that a reader which only needs the text of the notes need not run the scripts
// embedded in them. It is the counterpart of NewEntityFromFileWithSavedCalc for note lists.
func NewNotesFromFileWithSavedCalc(fileSystem fs.FS, filePath string) ([]*Note, error) {
	return loadRows[*Note](fileSystem, filePath, NoteListDataKind, json.WithUnmarshalers(savedCalcMarker))
}

// SaveNotes writes the Note list to the file as JSON.
func SaveNotes(notes []*Note, filePath string) error {
	return saveRows(filePath, NoteListDataKind, notes)
}

// NewNote creates a new Note.
func NewNote(owner DataOwner, parent *Note, container bool) *Note {
	var n Note
	n.TID = tid.MustNewTID(noteKind(container))
	n.parent = parent
	n.owner = owner
	n.MarkDown = n.Kind()
	n.SetOpen(container)
	return &n
}

func noteKind(container bool) byte {
	if container {
		return kinds.NoteContainer
	}
	return kinds.Note
}

// ID returns the local ID of this data.
func (n *Note) ID() tid.TID {
	return n.TID
}

// Container returns true if this is a container.
func (n *Note) Container() bool {
	return tid.IsKind(n.TID, kinds.NoteContainer)
}

// HasChildren returns true if this node has children.
func (n *Note) HasChildren() bool {
	return n.Container() && len(n.Children) > 0
}

// NodeChildren returns the children of this node, if any.
func (n *Note) NodeChildren() []*Note {
	return n.Children
}

// SetChildren sets the children of this node.
func (n *Note) SetChildren(children []*Note) {
	n.Children = children
}

// Parent returns the parent.
func (n *Note) Parent() *Note {
	return n.parent
}

// SetParent sets the parent.
func (n *Note) SetParent(parent *Note) {
	n.parent = parent
}

// IsOpen returns true if this node is currently open.
func (n *Note) IsOpen() bool {
	return IsNodeOpen(n)
}

// SetOpen sets the current open state for this node.
func (n *Note) SetOpen(open bool) {
	SetNodeOpen(n, open)
}

// Clone implements Node.
func (n *Note) Clone(from LibraryFile, owner DataOwner, parent *Note, mode CloneMode) *Note {
	other := NewNote(owner, parent, n.Container())
	other.AdjustSource(from, n.SourcedID, mode)
	other.SetOpen(n.IsOpen())
	other.ThirdParty = n.ThirdParty
	other.CopyFrom(n)
	if n.HasChildren() {
		other.Children = make([]*Note, 0, len(n.Children))
		for _, child := range n.Children {
			other.Children = append(other.Children, child.Clone(from, owner, other, mode))
		}
	}
	return other
}

// MarshalJSONTo implements json.MarshalerTo.
func (n *Note) MarshalJSONTo(enc *jsontext.Encoder) error {
	type calc struct {
		ResolvedText string `json:"resolved_text,omitzero"`
	}
	n.ClearUnusedFieldsForType()
	slices.Sort(n.Tags)
	return marshalNodeData(enc, &n.NoteData, func() *calc {
		if text := resolvedNotesFor(n.resolveText(), n.MarkDown); text != "" {
			return &calc{ResolvedText: text}
		}
		return nil
	})
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (n *Note) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var localData struct {
		NoteData
		// Old data fields
		Type     string `json:"type"`
		ExprText string `json:"text"`
		IsOpen   bool   `json:"open"`
		// Written for third parties and normally ignored on load; see keepSavedCalc.
		Calc jsontext.Value `json:"calc"`
	}
	if err := json.UnmarshalDecode(dec, &localData); err != nil {
		return err
	}
	open := fixupLegacyTID(&localData.TID, localData.Type, noteKind, kinds.Note, kinds.NoteContainer) &&
		localData.IsOpen
	n.NoteData = localData.NoteData
	if keepSavedCalc(dec) {
		n.savedResolvedText = savedCalc[savedNoteCalc](localData.Calc).ResolvedText
	}
	n.Replacements = nameable.Normalize(n.Replacements)
	migrateLegacyText(&n.MarkDown, localData.ExprText)
	n.ClearUnusedFieldsForType()
	finishNodeUnmarshal(n, &n.Tags, nil, open)
	return nil
}

// TextWithReplacements returns the text with any replacements applied.
func (n *Note) TextWithReplacements() string {
	return nameable.Apply(n.MarkDown, n.Replacements)
}

func (n *Note) String() string {
	return n.resolveText()
}

// StringWithSavedCalc returns what String returned when the note was last saved: its text with the embedded scripts
// resolved, as its file's "calc" object recorded it. It is for a note loaded by one of the loaders that keep the saved
// calc (NewEntityFromFileWithSavedCalc and its counterparts for note lists, templates and loot sheets), which spare
// themselves running those scripts. A note whose file recorded nothing -- resolving changed nothing, or the file
// predates the recording -- falls back to its text with the replacements applied.
func (n *Note) StringWithSavedCalc() string {
	if n.savedResolvedText != "" {
		return n.savedResolvedText
	}
	return n.TextWithReplacements()
}

func (n *Note) resolveText() string {
	return resolveFieldText(n.textScripts())
}

// TextScriptError returns what stops the scripts in the text from producing a result, one per line, or "" when nothing
// does. Without an entity, only syntax errors are reported.
func (n *Note) TextScriptError() string {
	return textScriptError(n.textScripts())
}

// textScripts returns what resolveText resolves the scripts of the text with.
func (n *Note) textScripts() (entity *Entity, self ScriptSelfProvider, text string, field *scriptField) {
	return textFieldScripts(n.TextWithReplacements(), func() (*Entity, ScriptSelfProvider, *scriptField) {
		return EntityFromNode(n), deferredNewScriptNote(n),
			&scriptField{shown: n.MarkDown, replacements: n.Replacements}
	})
}

// NotesHeaderData returns the header data information for the given note column.
func NotesHeaderData(columnID int) HeaderData {
	var data HeaderData
	switch columnID {
	case NoteTextColumn:
		data.Title = i18n.Text("Note")
		data.Primary = true
	case NoteTagsColumn:
		data = tagsHeaderData()
	case NoteReferenceColumn:
		data = pageRefHeaderData()
	case NoteLibSrcColumn:
		data = libSrcHeaderData()
	}
	return data
}

// CellData returns the cell data information for the given column.
func (n *Note) CellData(columnID int, data *CellData) {
	data.Self = n
	switch columnID {
	case NoteTextColumn:
		data.Type = cell.Markdown
		data.Primary = n.resolveText()
		data.ScriptError = n.TextScriptError()
	case NoteTagsColumn:
		fillTagsCell(data, n.Tags)
	case NoteReferenceColumn, PageRefCellAlias:
		fillPageRefCell(data, n.PageRef, n.PageRefHighlight, n.resolveText)
	case NoteLibSrcColumn:
		fillLibSrcCell(data, n.owner, n)
	}
}

// Depth returns the number of parents this node has.
func (n *Note) Depth() int {
	count := 0
	p := n.parent
	for p != nil {
		count++
		p = p.parent
	}
	return count
}

// DataOwner returns the data owner.
func (n *Note) DataOwner() DataOwner {
	return n.owner
}

// SetDataOwner sets the data owner and configures any sub-components as needed.
func (n *Note) SetDataOwner(owner DataOwner) {
	n.owner = owner
	if n.Container() {
		for _, child := range n.Children {
			child.SetDataOwner(owner)
		}
	}
}

// Enabled returns true if this node is enabled.
func (n *Note) Enabled() bool {
	return true
}

// TagList returns the list of tags.
func (n *Note) TagList() []string {
	return n.Tags
}

// NameableReplacements returns the replacements to be used with Nameables.
func (n *Note) NameableReplacements() map[string]string {
	if n == nil {
		return nil
	}
	return n.Replacements
}

// FillWithNameableKeys adds any nameable keys found to the provided map.
func (n *Note) FillWithNameableKeys(m, existing map[string]string) {
	if existing == nil {
		existing = n.Replacements
	}
	nameable.Extract(m, existing, n.MarkDown)
}

// ApplyNameableKeys replaces any nameable keys found with the corresponding values in the provided map.
func (n *Note) ApplyNameableKeys(m map[string]string) {
	needed := make(map[string]string)
	n.FillWithNameableKeys(needed, nil)
	n.Replacements = nameable.Reduce(needed, m)
}

// CanConvertToFromContainer returns true if this node can be converted to/from a container.
func (n *Note) CanConvertToFromContainer() bool {
	return !n.Container() || !n.HasChildren()
}

// ConvertToContainer converts this node to a container.
func (n *Note) ConvertToContainer() {
	n.TID = tid.TID(kinds.NoteContainer) + n.TID[1:]
}

// ConvertToNonContainer converts this node to a non-container.
func (n *Note) ConvertToNonContainer() {
	n.TID = tid.TID(kinds.Note) + n.TID[1:]
}

// Kind returns the kind of data.
func (n *Note) Kind() string {
	if n.Container() {
		return i18n.Text("Note Container")
	}
	return i18n.Text("Note")
}

// ClearUnusedFieldsForType zeroes out the fields that are not applicable to this type (container vs not-container).
func (n *Note) ClearUnusedFieldsForType() {
	if !n.Container() {
		n.Children = nil
	}
}

// SyncWithSource synchronizes this data with the source.
func (n *Note) SyncWithSource() {
	syncFromSource(n, func(other *Note) {
		n.NoteSyncData = other.NoteSyncData
		n.Tags = slices.Clone(other.Tags)
		n.Nameables = nameable.CloneDetails(other.Nameables)
	})
}

// Hash writes this object's contents into the hasher. Note that this only hashes the data that is considered to be
// "source" data, i.e. not expected to be modified by the user after copying from a library.
func (n *Note) Hash(h hash.Hash) {
	xhash.Num8(h, syncKind(n))
	n.hash(h)
}

func (n *NoteSyncData) hash(h hash.Hash) {
	xhash.StringWithLen(h, n.MarkDown)
	xhash.StringWithLen(h, n.PageRef)
	xhash.StringWithLen(h, n.PageRefHighlight)
	hashStrings(h, n.Tags)
	n.nameablesSyncData.hash(h)
}

// CopyFrom implements EditorData.
func (n *NoteEditData) CopyFrom(other *Note) {
	n.copyFrom(&other.NoteEditData)
}

// SetNameableReplacements sets the replacements to be used with Nameables.
func (n *NoteEditData) SetNameableReplacements(replacements map[string]string) {
	n.Replacements = replacements
}

// ApplyTo implements EditorData.
func (n *NoteEditData) ApplyTo(other *Note) {
	other.copyFrom(n)
	slices.Sort(other.Tags)
}

func (n *NoteEditData) copyFrom(other *NoteEditData) {
	*n = *other
	n.Tags = slices.Clone(other.Tags)
	n.Replacements = maps.Clone(other.Replacements)
	n.Nameables = nameable.CloneDetails(other.Nameables)
}
