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
	"io/fs"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/autoscale"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/updatecheck"
	"github.com/richardwilkes/gcs/v5/model/jio"
	"github.com/richardwilkes/gcs/v5/model/library"
	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/geom"
	"github.com/richardwilkes/toolbox/v2/xos"
	"github.com/richardwilkes/unison"
)

// Default, minimum & maximum values for the general numeric settings
var (
	InitialPointsDef           = fxp.OneHundredFifty
	InitialPointsMin           fxp.Int
	InitialPointsMax           = fxp.TenMillionMinusOne
	TooltipDelayDef            = fxp.ThreeQuarters
	TooltipDelayMin            fxp.Int
	TooltipDelayMax            = fxp.Thirty
	TooltipDismissalDef        = fxp.Sixty
	TooltipDismissalMin        = fxp.One
	TooltipDismissalMax        = fxp.ThirtySixHundred
	ScrollWheelMultiplierMin   = fxp.One
	ScrollWheelMultiplierMax   = fxp.TenThousandMinusOne
	PermittedScriptExecTimeDef = fxp.FromStringForced("0.05")
	PermittedScriptExecTimeMin = fxp.FromStringForced("0.001")
	PermittedScriptExecTimeMax = fxp.Half
	CursorSizeDef              = int(unison.DefaultCursorSize().Width)
)

// Default, minimum & maximum values for the general numeric settings that can be constants
const (
	MonitorResolutionMin       = 72
	MonitorResolutionMax       = 300
	ImageResolutionDef         = 200
	ImageResolutionMin         = 50
	ImageResolutionMax         = 400
	InitialUIScaleMin          = 50
	InitialUIScaleMax          = 400
	InitialNavigatorUIScaleDef = 100
	InitialListUIScaleDef      = 100
	InitialEditorUIScaleDef    = 100
	InitialSheetUIScaleDef     = 100
	InitialPDFUIScaleDef       = 100
	InitialMarkdownUIScaleDef  = 100
	InitialImageUIScaleDef     = 100
	InitialPDFAutoScaling      = autoscale.No
	InitialAppUpdateCheck      = updatecheck.AtLaunch
	InitialLibraryUpdateCheck  = updatecheck.AtLaunch
	AutoColWidthMin            = 50
	AutoColWidthMax            = 9999
	MaximumAutoColWidthDef     = 800
	CursorSizeMin              = unison.MinCursorSize
	CursorSizeMax              = unison.MaxCursorSize
)

const currentGeneralSettingsVersion = 3

// GeneralSettings holds the application's general settings.
type GeneralSettings struct {
	DefaultPlayerName           string             `json:"default_player_name,omitzero"`
	DefaultTechLevel            string             `json:"default_tech_level,omitzero"`
	CalendarName                string             `json:"calendar_ref,omitzero"`
	ExternalPDFCmdLine          string             `json:"external_pdf_cmd_line,omitzero"`
	InitialPoints               fxp.Int            `json:"initial_points"`
	TooltipDelay                fxp.Int            `json:"tooltip_delay"`
	TooltipDismissal            fxp.Int            `json:"tooltip_dismissal"`
	ScrollWheelMultiplier       fxp.Int            `json:"scroll_wheel_multiplier"`
	PermittedPerScriptExecTime  fxp.Int            `json:"permitted_per_script_exec_time,omitzero"`
	Version                     int                `json:"version,omitzero"`
	NavigatorUIScale            int                `json:"navigator_scale"`
	InitialListUIScale          int                `json:"initial_list_scale"`
	InitialEditorUIScale        int                `json:"initial_editor_scale"`
	InitialSheetUIScale         int                `json:"initial_sheet_scale"`
	InitialPDFUIScale           int                `json:"initial_pdf_scale"`
	InitialMarkdownUIScale      int                `json:"initial_md_scale"`
	InitialImageUIScale         int                `json:"initial_img_scale"`
	MaximumAutoColWidth         int                `json:"maximum_auto_col_width"`
	ImageResolution             int                `json:"image_resolution"`
	MonitorResolution           int                `json:"monitor_resolution,omitzero"`
	CursorSize                  int                `json:"cursor_size"`
	PDFAutoScaling              autoscale.Option   `json:"pdf_auto_scaling,omitzero"`
	AppUpdateCheck              updatecheck.Option `json:"app_update_check,omitzero"`
	LibraryUpdateCheck          updatecheck.Option `json:"library_update_check,omitzero"`
	AutoFillProfile             bool               `json:"auto_fill_profile"`
	AutoAddNaturalAttacks       bool               `json:"add_natural_attacks"`
	GroupContainersOnSort       bool               `json:"group_containers_on_sort"`
	InitialFieldClickSelectsAll bool               `json:"initial_field_click_selects_all"`
	RestoreWorkspaceOnStart     bool               `json:"restore_workspace_on_start"`
	ExpandPageReferences        bool               `json:"expand_page_references"`
	FocusForReading             bool               `json:"focus_for_reading,omitzero"`
	// InitialSheetPaginated is whether a character sheet opens showing pages of the paper's size, as many across as fit,
	// rather than one continuous page. Unlike the printed pages, they show an empty list that can be added to, so they
	// can break elsewhere.
	InitialSheetPaginated bool `json:"initial_sheet_paginated"`
	// InitialListLocked is whether a list file opens locked against changes. A new list always opens unlocked.
	InitialListLocked bool `json:"initial_list_locked,omitzero"`
	// ShowScriptLineNumbers is whether the fields that edit scripts show line numbers.
	ShowScriptLineNumbers bool `json:"show_script_line_numbers,omitzero"`
}

// NewGeneralSettings creates settings with factory defaults.
func NewGeneralSettings() *GeneralSettings {
	return &GeneralSettings{
		DefaultPlayerName:          xos.CurrentUserName(),
		DefaultTechLevel:           "3",
		InitialPoints:              InitialPointsDef,
		TooltipDelay:               TooltipDelayDef,
		TooltipDismissal:           TooltipDismissalDef,
		ScrollWheelMultiplier:      fxp.FromFloat(unison.MouseWheelMultiplier),
		PermittedPerScriptExecTime: PermittedScriptExecTimeDef,
		Version:                    currentGeneralSettingsVersion,
		NavigatorUIScale:           InitialNavigatorUIScaleDef,
		InitialListUIScale:         InitialListUIScaleDef,
		InitialEditorUIScale:       InitialEditorUIScaleDef,
		InitialSheetUIScale:        InitialSheetUIScaleDef,
		InitialPDFUIScale:          InitialPDFUIScaleDef,
		InitialMarkdownUIScale:     InitialMarkdownUIScaleDef,
		InitialImageUIScale:        InitialImageUIScaleDef,
		MaximumAutoColWidth:        MaximumAutoColWidthDef,
		ImageResolution:            ImageResolutionDef,
		CursorSize:                 CursorSizeDef,
		PDFAutoScaling:             InitialPDFAutoScaling,
		AppUpdateCheck:             InitialAppUpdateCheck,
		LibraryUpdateCheck:         InitialLibraryUpdateCheck,
		AutoFillProfile:            true,
		AutoAddNaturalAttacks:      true,
		RestoreWorkspaceOnStart:    true,
		ExpandPageReferences:       true,
		InitialSheetPaginated:      true,
	}
}

// NewGeneralSettingsFromFile loads new settings from a file. The settings are held under the "general" member, beside
// the header. Files written before they carried a header hold them either there or at the top level, where "version" is
// the settings' own revision rather than a data version; that revision is never above 3, so checking it as a data
// version with no minimum refuses none of them. The header is not embedded in the struct decoded here, since its
// "version" would then sit at the same depth as the one in the embedded settings and json would drop both.
func NewGeneralSettingsFromFile(fileSystem fs.FS, filePath string) (*GeneralSettings, error) {
	var data struct {
		GeneralSettings
		OldLocation *GeneralSettings `json:"general"`
	}
	if err := jio.LoadVersionedFileWithMinimum(fileSystem, filePath, &data, GeneralSettingsDataKind, 0); err != nil {
		return nil, err
	}
	var s *GeneralSettings
	if data.OldLocation != nil {
		s = data.OldLocation
	} else {
		settings := data.GeneralSettings
		s = &settings
	}
	s.EnsureValidity()
	return s, nil
}

// Save writes the settings to the file as JSON, under the "general" member beside the header, since the settings' own
// "version" would otherwise collide with the header's.
func (s *GeneralSettings) Save(filePath string) error {
	s.EnsureValidity()
	return jio.SaveToFile(filePath, &struct {
		jio.Header
		General *GeneralSettings `json:"general"`
	}{
		Header:  jio.NewHeader(GeneralSettingsDataKind),
		General: s,
	})
}

// UpdateToolTipTiming updates the default tooltip theme to use the timing values from this object.
func (s *GeneralSettings) UpdateToolTipTiming() {
	unison.DefaultTooltipTheme.Delay = fxp.SecondsToDuration(s.TooltipDelay)
	unison.DefaultTooltipTheme.Dismissal = fxp.SecondsToDuration(s.TooltipDismissal)
}

// UpdateCursorSize updates the size unison builds cursors at to the value from this object.
func (s *GeneralSettings) UpdateCursorSize() {
	unison.SetCursorSize(geom.NewSize(float32(s.CursorSize), float32(s.CursorSize)))
}

// UpdateFocusForReading hands the FocusForReading setting to unison, which keeps its own copy. EnsureValidity calls it.
func (s *GeneralSettings) UpdateFocusForReading() {
	unison.SetFocusForReading(s.FocusForReading)
}

// CalendarRef returns the CalendarRef these settings refer to.
func (s *GeneralSettings) CalendarRef(libraries *library.Libraries) *CalendarRef {
	ref := LookupCalendarRef(s.CalendarName, libraries)
	if ref == nil {
		if ref = LookupCalendarRef("Gregorian", libraries); ref == nil {
			xos.ExitIfErr(errs.New("unable to load default calendar (Gregorian)"))
		}
	}
	return ref
}

// MonitorPPI returns the monitor PPI to use, either from the settings or from the primary display.
func (s *GeneralSettings) MonitorPPI() int {
	if s.MonitorResolution != 0 {
		return s.MonitorResolution
	}
	return monitorPPIForDisplay(unison.PrimaryDisplay())
}

// monitorPPIForDisplay derives the monitor PPI from a display, defaulting to 108 when the display is unavailable (on
// some Linux configurations PrimaryDisplay() returns nil when no monitor is enumerated) or reports values that would
// yield a non-positive result.
func monitorPPIForDisplay(d *unison.Display) int {
	if d != nil && d.Scale.X != 0 {
		if ppi := int(float32(d.PPI) / d.Scale.X); ppi > 0 {
			return ppi
		}
	}
	return 108
}

// EnsureValidity checks the current settings for validity and if they aren't valid, makes them so.
func (s *GeneralSettings) EnsureValidity() {
	if s.Version != currentGeneralSettingsVersion {
		if s.Version < 1 {
			// Adjust from old default of 150% to new default of 100%
			s.InitialSheetUIScale = s.InitialSheetUIScale * 100 / 150
		}
		if s.Version < 2 {
			// This setting didn't exist before, so enable it to match the new default behavior.
			s.ExpandPageReferences = true
		}
		if s.Version < 3 {
			// This setting didn't exist before, so enable it to match the new default behavior.
			s.InitialSheetPaginated = true
		}
		s.Version = currentGeneralSettingsVersion
	}
	s.InitialPoints = fxp.ResetIfOutOfRange(s.InitialPoints, InitialPointsMin, InitialPointsMax, InitialPointsDef)
	s.TooltipDelay = fxp.ResetIfOutOfRange(s.TooltipDelay, TooltipDelayMin, TooltipDelayMax, TooltipDelayDef)
	s.TooltipDismissal = fxp.ResetIfOutOfRange(s.TooltipDismissal, TooltipDismissalMin, TooltipDismissalMax,
		TooltipDismissalDef)
	s.PermittedPerScriptExecTime = fxp.ResetIfOutOfRange(s.PermittedPerScriptExecTime, PermittedScriptExecTimeMin,
		PermittedScriptExecTimeMax, PermittedScriptExecTimeDef)
	s.ScrollWheelMultiplier = fxp.ResetIfOutOfRange(s.ScrollWheelMultiplier, ScrollWheelMultiplierMin,
		ScrollWheelMultiplierMax, fxp.FromFloat(unison.MouseWheelMultiplier))
	if s.MonitorResolution != 0 {
		s.MonitorResolution = fxp.ResetIfOutOfRange(s.MonitorResolution, MonitorResolutionMin, MonitorResolutionMax, 0)
	}
	s.ImageResolution = fxp.ResetIfOutOfRange(s.ImageResolution, ImageResolutionMin, ImageResolutionMax,
		ImageResolutionDef)
	s.NavigatorUIScale = fxp.ResetIfOutOfRange(s.NavigatorUIScale, InitialUIScaleMin, InitialUIScaleMax,
		InitialNavigatorUIScaleDef)
	s.InitialListUIScale = fxp.ResetIfOutOfRange(s.InitialListUIScale, InitialUIScaleMin, InitialUIScaleMax,
		InitialListUIScaleDef)
	s.InitialEditorUIScale = fxp.ResetIfOutOfRange(s.InitialEditorUIScale, InitialUIScaleMin, InitialUIScaleMax,
		InitialEditorUIScaleDef)
	s.InitialSheetUIScale = fxp.ResetIfOutOfRange(s.InitialSheetUIScale, InitialUIScaleMin, InitialUIScaleMax,
		InitialSheetUIScaleDef)
	s.InitialPDFUIScale = fxp.ResetIfOutOfRange(s.InitialPDFUIScale, InitialUIScaleMin, InitialUIScaleMax,
		InitialPDFUIScaleDef)
	s.InitialMarkdownUIScale = fxp.ResetIfOutOfRange(s.InitialMarkdownUIScale, InitialUIScaleMin, InitialUIScaleMax,
		InitialMarkdownUIScaleDef)
	s.InitialImageUIScale = fxp.ResetIfOutOfRange(s.InitialImageUIScale, InitialUIScaleMin, InitialUIScaleMax,
		InitialImageUIScaleDef)
	s.MaximumAutoColWidth = fxp.ResetIfOutOfRange(s.MaximumAutoColWidth, AutoColWidthMin, AutoColWidthMax,
		MaximumAutoColWidthDef)
	s.CursorSize = fxp.ResetIfOutOfRange(s.CursorSize, CursorSizeMin, CursorSizeMax, CursorSizeDef)
	s.PDFAutoScaling = s.PDFAutoScaling.EnsureValid()
	s.AppUpdateCheck = s.AppUpdateCheck.EnsureValid()
	s.LibraryUpdateCheck = s.LibraryUpdateCheck.EnsureValid()
	s.UpdateToolTipTiming()
	s.UpdateCursorSize()
	s.UpdateFocusForReading()
}
