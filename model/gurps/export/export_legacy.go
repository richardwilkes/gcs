// Copyright (c) 1998-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package export

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/richardwilkes/gcs/v5/model/colors"
	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/encumbrance"
	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/xbytes"
	"github.com/richardwilkes/toolbox/v2/xfilepath"
)

const (
	descriptionExportKey        = "DESCRIPTION"
	descriptionPrimaryExportKey = "DESCRIPTION_PRIMARY"
	idExportKey                 = "ID"
	nameExportKey               = "NAME"
	parentIDExportKey           = "PARENT_ID"
	pointsExportKey             = "POINTS"
	refExportKey                = "REF"
	satisfiedExportKey          = "SATISFIED"
	styleIndentWarningExportKey = "STYLE_INDENT_WARNING"
	techLevelExportKey          = "TL"
	typeExportKey               = "TYPE"
	weightExportKey             = "WEIGHT"
	fpAttrID                    = "fp"
)

// attributeKeySuffixes maps the recognized attribute key suffixes to the value they emit. The order is significant:
// longer suffixes that end with a shorter one must come first.
var attributeKeySuffixes = []struct {
	suffix string
	value  func(attr *gurps.Attribute, def *gurps.AttributeDef) string
}{
	{suffix: "_full_name", value: attributeName((*gurps.AttributeDef).ResolveFullName)},
	{suffix: "_combined_name", value: attributeName((*gurps.AttributeDef).CombinedName)},
	{suffix: "_name", value: attributeName((*gurps.AttributeDef).ResolveName)},
	{suffix: "_points", value: func(attr *gurps.Attribute, _ *gurps.AttributeDef) string { return attr.PointCost().String() }},
	{suffix: "_current", value: func(attr *gurps.Attribute, _ *gurps.AttributeDef) string { return attr.Current().String() }},
}

// attributeName returns an attributeKeySuffixes value giving what name returns for the definition, or nothing for a
// separator with neither name, which the sheet draws as a plain line rather than titling it with its ID.
func attributeName(name func(*gurps.AttributeDef) string) func(*gurps.Attribute, *gurps.AttributeDef) string {
	return func(_ *gurps.Attribute, def *gurps.AttributeDef) string {
		if def.IsSeparator() && def.Name == "" && def.FullName == "" {
			return ""
		}
		return name(def)
	}
}

type legacyExporter struct {
	entity             *gurps.Entity
	points             *gurps.PointsBreakdown
	template           []byte
	pos                int
	exportPath         string
	onlyTags           map[string]bool
	excludedTags       map[string]bool
	out                *bufio.Writer
	encodeText         bool
	enhancedKeyParsing bool
}

// legacyTextExport performs the text template export function that matches the old Java code base.
func legacyTextExport(entity *gurps.Entity, tmpl []byte, exportPath string) (err error) {
	ex := &legacyExporter{
		entity:       entity,
		points:       entity.PointsBreakdown(),
		template:     tmpl,
		exportPath:   exportPath,
		onlyTags:     make(map[string]bool),
		excludedTags: make(map[string]bool),
		encodeText:   true,
	}
	var out *os.File
	if out, err = os.Create(exportPath); err != nil {
		return errs.Wrap(err)
	}
	ex.out = bufio.NewWriter(out)
	defer func() { //nolint:gosec // Yes, this is safe
		if flushErr := ex.out.Flush(); flushErr != nil && err == nil {
			err = errs.Wrap(flushErr)
		}
		if closeErr := out.Close(); closeErr != nil && err == nil {
			err = errs.Wrap(closeErr)
		}
	}()
	pending := ex.processBuffer(ex.template, func(key string, _ []byte, index int) int {
		// The top-level key handlers extract their loop bodies relative to ex.pos, so it has to track the scanner's
		// position across each call and the scanner has to resume from wherever the handler left it.
		ex.pos = index
		if err = ex.emitKey(key); err != nil {
			return len(ex.template) // Stop scanning; the error is returned below.
		}
		return ex.pos
	})
	if err != nil {
		return err
	}
	// Unlike a loop body, the top-level template emits a key that runs right up to the end of the text.
	if pending != "" {
		ex.pos = len(ex.template)
		return ex.emitKey(pending)
	}
	return nil
}

func (ex *legacyExporter) emitKey(key string) error {
	switch key {
	case "GRID_TEMPLATE":
		ex.out.WriteString(ex.entity.SheetSettings.Layout.HTMLGridTemplate())
	case "ENCODING_OFF":
		ex.encodeText = false
	case "ENHANCED_KEY_PARSING":
		ex.enhancedKeyParsing = true
	case "PORTRAIT":
		if ex.entity.Profile.CanExportPortrait() {
			if ext := ex.entity.Profile.PortraitExtension(); ext != "" {
				leafName := xfilepath.TrimExtension(filepath.Base(ex.exportPath)) + ext
				if err := os.WriteFile(filepath.Join(filepath.Dir(ex.exportPath), leafName), ex.entity.Profile.PortraitData, 0o640); err != nil {
					return errs.Wrap(err)
				}
				ex.out.WriteString(url.PathEscape(leafName))
			}
		}
	case "PORTRAIT_EMBEDDED":
		if len(ex.entity.Profile.PortraitData) != 0 {
			ex.out.WriteString("data:")
			ex.out.WriteString(http.DetectContentType(ex.entity.Profile.PortraitData))
			ex.out.WriteString(";base64,")
			ex.out.WriteString(base64.StdEncoding.EncodeToString(ex.entity.Profile.PortraitData))
		}
	case nameExportKey:
		ex.writeEncodedText(ex.entity.Profile.Name)
	case "TITLE":
		ex.writeEncodedText(ex.entity.Profile.Title)
	case "ORGANIZATION":
		ex.writeEncodedText(ex.entity.Profile.Organization)
	case "RELIGION":
		ex.writeEncodedText(ex.entity.Profile.Religion)
	case "PLAYER":
		ex.writeEncodedText(ex.entity.Profile.PlayerName)
	case "CREATED_ON":
		ex.writeEncodedText(ex.entity.CreatedOn.String())
	case "MODIFIED_ON":
		ex.writeEncodedText(ex.entity.ModifiedOn.String())
	case "TOTAL_POINTS":
		if ex.entity.SheetSettings.ExcludeUnspentPointsFromTotal {
			ex.writeEncodedText(ex.points.Total().String())
		} else {
			ex.writeEncodedText(ex.entity.TotalPoints.String())
		}
	case "ATTRIBUTE_POINTS":
		ex.writeEncodedText(ex.points.Attributes.String())
	case "ST_POINTS":
		ex.writeEncodedText(ex.entity.Attributes.Cost(gurps.StrengthID).String())
	case "DX_POINTS":
		ex.writeEncodedText(ex.entity.Attributes.Cost(gurps.DexterityID).String())
	case "IQ_POINTS":
		ex.writeEncodedText(ex.entity.Attributes.Cost(gurps.IntelligenceID).String())
	case "HT_POINTS":
		ex.writeEncodedText(ex.entity.Attributes.Cost(gurps.HealthID).String())
	case "PERCEPTION_POINTS":
		ex.writeEncodedText(ex.entity.Attributes.Cost("per").String())
	case "WILL_POINTS":
		ex.writeEncodedText(ex.entity.Attributes.Cost("will").String())
	case "FP_POINTS":
		ex.writeEncodedText(ex.entity.Attributes.Cost(fpAttrID).String())
	case "HP_POINTS":
		ex.writeEncodedText(ex.entity.Attributes.Cost(gurps.HitPointsID).String())
	case "BASIC_SPEED_POINTS":
		ex.writeEncodedText(ex.entity.Attributes.Cost(gurps.BasicSpeedID).String())
	case "BASIC_MOVE_POINTS":
		ex.writeEncodedText(ex.entity.Attributes.Cost(gurps.BasicMoveID).String())
	case "ADVANTAGE_POINTS":
		ex.writeEncodedText(ex.points.Advantages.String())
	case "DISADVANTAGE_POINTS":
		ex.writeEncodedText(ex.points.Disadvantages.String())
	case "QUIRK_POINTS":
		ex.writeEncodedText(ex.points.Quirks.String())
	case "RACE_POINTS", "ANCESTRY_POINTS":
		ex.writeEncodedText(ex.points.Ancestry.String())
	case "SKILL_POINTS":
		ex.writeEncodedText(ex.points.Skills.String())
	case "SPELL_POINTS":
		ex.writeEncodedText(ex.points.Spells.String())
	case "UNSPENT_POINTS", "EARNED_POINTS":
		ex.writeEncodedText(ex.entity.UnspentPoints().String())
	case "HEIGHT":
		ex.writeEncodedText(ex.entity.SheetSettings.DefaultLengthUnits.Format(ex.entity.Profile.Height))
	case weightExportKey:
		ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(ex.entity.Profile.Weight))
	case "GENDER":
		ex.writeEncodedText(ex.entity.Profile.Gender)
	case "HAIR":
		ex.writeEncodedText(ex.entity.Profile.Hair)
	case "EYES":
		ex.writeEncodedText(ex.entity.Profile.Eyes)
	case "AGE":
		ex.writeEncodedText(ex.entity.Profile.Age)
	case "SIZE":
		ex.writeEncodedText(fmt.Sprintf("%+d", ex.entity.Profile.AdjustedSizeModifier()))
	case "SKIN":
		ex.writeEncodedText(ex.entity.Profile.Skin)
	case "BIRTHDAY":
		ex.writeEncodedText(ex.entity.Profile.Birthday)
	case techLevelExportKey:
		ex.writeEncodedText(ex.entity.Profile.TechLevel)
	case "HAND":
		ex.writeEncodedText(ex.entity.Profile.Handedness)
	case "ST":
		ex.writeAttribute(gurps.StrengthID, (*gurps.Attribute).Maximum)
	case "DX":
		ex.writeAttribute(gurps.DexterityID, (*gurps.Attribute).Maximum)
	case "IQ":
		ex.writeAttribute(gurps.IntelligenceID, (*gurps.Attribute).Maximum)
	case "HT":
		ex.writeAttribute(gurps.HealthID, (*gurps.Attribute).Maximum)
	case "FP":
		ex.writeAttribute(fpAttrID, (*gurps.Attribute).Current)
	case "BASIC_FP":
		ex.writeAttribute(fpAttrID, (*gurps.Attribute).Maximum)
	case "HP":
		ex.writeAttribute(gurps.HitPointsID, (*gurps.Attribute).Current)
	case "BASIC_HP":
		ex.writeAttribute(gurps.HitPointsID, (*gurps.Attribute).Maximum)
	case "WILL":
		ex.writeAttribute("will", (*gurps.Attribute).Maximum)
	case "FRIGHT_CHECK":
		ex.writeAttribute("fright_check", (*gurps.Attribute).Maximum)
	case "BASIC_SPEED":
		ex.writeAttribute(gurps.BasicSpeedID, (*gurps.Attribute).Maximum)
	case "BASIC_MOVE":
		ex.writeAttribute(gurps.BasicMoveID, (*gurps.Attribute).Maximum)
	case "PERCEPTION":
		ex.writeAttribute("per", (*gurps.Attribute).Maximum)
	case "VISION":
		ex.writeAttribute("vision", (*gurps.Attribute).Maximum)
	case "HEARING":
		ex.writeAttribute("hearing", (*gurps.Attribute).Maximum)
	case "TASTE_SMELL":
		ex.writeAttribute("taste_smell", (*gurps.Attribute).Maximum)
	case "TOUCH":
		ex.writeAttribute("touch", (*gurps.Attribute).Maximum)
	case "THRUST":
		ex.writeEncodedText(gurps.Roller.Format(ex.entity.Thrust()))
	case "SWING":
		ex.writeEncodedText(gurps.Roller.Format(ex.entity.Swing()))
	case "GENERAL_DR":
		dr := 0
		if torso := ex.entity.SheetSettings.BodyType.LookupLocationByID(ex.entity, gurps.TorsoID); torso != nil {
			dr = torso.DR(ex.entity, nil, nil)[gurps.AllID]
		}
		ex.writeEncodedText(strconv.Itoa(dr))
	case "CURRENT_DODGE":
		ex.writeEncodedText(strconv.Itoa(ex.entity.Dodge(ex.entity.EncumbranceLevel(false))))
	case "CURRENT_MOVE":
		ex.writeEncodedText(strconv.Itoa(ex.entity.Move(ex.entity.EncumbranceLevel(false))))
	case "BEST_CURRENT_PARRY":
		best := "-"
		bestValue := fxp.Min
		for _, w := range ex.entity.Weapons(true, false, true) {
			if parry := w.ResolvedParry(nil); parry.CanParry && parry.Modifier > bestValue {
				best = parry.String()
				bestValue = parry.Modifier
			}
		}
		ex.writeEncodedText(best)
	case "BEST_CURRENT_BLOCK":
		best := "-"
		bestValue := fxp.Min
		for _, w := range ex.entity.Weapons(true, false, true) {
			if block := w.ResolvedBlock(nil); block.CanBlock && block.Modifier > bestValue {
				best = block.String()
				bestValue = block.Modifier
			}
		}
		ex.writeEncodedText(best)
	case "TIRED":
		ex.writePoolThreshold(fpAttrID, "tired")
	case "FP_COLLAPSE":
		ex.writePoolThreshold(fpAttrID, "collapse")
	case "UNCONSCIOUS":
		ex.writePoolThreshold(fpAttrID, "unconscious")
	case "REELING":
		ex.writePoolThreshold(gurps.HitPointsID, "reeling")
	case "HP_COLLAPSE":
		ex.writePoolThreshold(gurps.HitPointsID, "collapse")
	case "DEATH_CHECK_1":
		ex.writePoolThreshold(gurps.HitPointsID, "dying #1")
	case "DEATH_CHECK_2":
		ex.writePoolThreshold(gurps.HitPointsID, "dying #2")
	case "DEATH_CHECK_3":
		ex.writePoolThreshold(gurps.HitPointsID, "dying #3")
	case "DEATH_CHECK_4":
		ex.writePoolThreshold(gurps.HitPointsID, "dying #4")
	case "DEAD":
		ex.writePoolThreshold(gurps.HitPointsID, "dead")
	case "BASIC_LIFT":
		ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(ex.entity.BasicLift()))
	case "ONE_HANDED_LIFT":
		ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(ex.entity.OneHandedLift()))
	case "TWO_HANDED_LIFT":
		ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(ex.entity.TwoHandedLift()))
	case "SHOVE":
		ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(ex.entity.ShoveAndKnockOver()))
	case "RUNNING_SHOVE":
		ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(ex.entity.RunningShoveAndKnockOver()))
	case "CARRY_ON_BACK":
		ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(ex.entity.CarryOnBack()))
	case "SHIFT_SLIGHTLY":
		ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(ex.entity.ShiftSlightly()))
	case "CARRIED_WEIGHT":
		ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(ex.entity.WeightCarried(false)))
	case "CARRIED_VALUE":
		ex.writeEncodedText("$" + ex.entity.WealthCarried().String())
	case "OTHER_EQUIPMENT_VALUE":
		ex.writeEncodedText("$" + ex.entity.WealthNotCarried().String())
	case "NOTES":
		needBlanks := false
		gurps.Traverse(func(n *gurps.Note) bool {
			if needBlanks {
				ex.writeEncodedText("\n\n")
			} else {
				needBlanks = true
			}
			ex.writeEncodedText(n.String())
			return false
		}, false, false, ex.entity.Notes...)
	case "RACE", "ANCESTRY":
		ex.writeEncodedText(ex.entity.Ancestry().Name)
	case "BODY_TYPE":
		ex.writeEncodedText(ex.entity.SheetSettings.BodyType.Name)
	case "ENCUMBRANCE_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(len(encumbrance.Levels)))
	case "ENCUMBRANCE_LOOP_START":
		ex.processEncumbranceLoop(ex.extractUpToMarker("ENCUMBRANCE_LOOP_END"))
	case "HIT_LOCATION_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(len(ex.entity.SheetSettings.BodyType.Locations)))
	case "HIT_LOCATION_LOOP_START":
		ex.processHitLocationLoop(ex.extractUpToMarker("HIT_LOCATION_LOOP_END"))
	case "ADVANTAGES_LOOP_COUNT":
		ex.writeTraitLoopCount(ex.includeByTraitTags)
	case "ADVANTAGES_LOOP_START":
		ex.processTraitLoop(ex.extractUpToMarker("ADVANTAGES_LOOP_END"), ex.includeByTraitTags)
	case "ADVANTAGES_ALL_LOOP_COUNT":
		ex.writeTraitLoopCount(ex.includeAdvantagesAndPerks)
	case "ADVANTAGES_ALL_LOOP_START":
		ex.processTraitLoop(ex.extractUpToMarker("ADVANTAGES_ALL_LOOP_END"), ex.includeAdvantagesAndPerks)
	case "ADVANTAGES_ONLY_LOOP_COUNT":
		ex.writeTraitLoopCount(ex.includeAdvantages)
	case "ADVANTAGES_ONLY_LOOP_START":
		ex.processTraitLoop(ex.extractUpToMarker("ADVANTAGES_ONLY_LOOP_END"), ex.includeAdvantages)
	case "DISADVANTAGES_LOOP_COUNT":
		ex.writeTraitLoopCount(ex.includeDisadvantages)
	case "DISADVANTAGES_LOOP_START":
		ex.processTraitLoop(ex.extractUpToMarker("DISADVANTAGES_LOOP_END"), ex.includeDisadvantages)
	case "DISADVANTAGES_ALL_LOOP_COUNT":
		ex.writeTraitLoopCount(ex.includeDisadvantagesAndQuirks)
	case "DISADVANTAGES_ALL_LOOP_START":
		ex.processTraitLoop(ex.extractUpToMarker("DISADVANTAGES_ALL_LOOP_END"), ex.includeDisadvantagesAndQuirks)
	case "QUIRKS_LOOP_COUNT":
		ex.writeTraitLoopCount(ex.includeQuirks)
	case "QUIRKS_LOOP_START":
		ex.processTraitLoop(ex.extractUpToMarker("QUIRKS_LOOP_END"), ex.includeQuirks)
	case "PERKS_LOOP_COUNT":
		ex.writeTraitLoopCount(ex.includePerks)
	case "PERKS_LOOP_START":
		ex.processTraitLoop(ex.extractUpToMarker("PERKS_LOOP_END"), ex.includePerks)
	case "LANGUAGES_LOOP_COUNT":
		ex.writeTraitLoopCount(ex.includeLanguages)
	case "LANGUAGES_LOOP_START":
		ex.processTraitLoop(ex.extractUpToMarker("LANGUAGES_LOOP_END"), ex.includeLanguages)
	case "CULTURAL_FAMILIARITIES_LOOP_COUNT":
		ex.writeTraitLoopCount(ex.includeCulturalFamiliarities)
	case "CULTURAL_FAMILIARITIES_LOOP_START":
		ex.processTraitLoop(ex.extractUpToMarker("CULTURAL_FAMILIARITIES_LOOP_END"), ex.includeCulturalFamiliarities)
	case "SKILLS_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(gurps.CountNodes(ex.entity.Skills, true, nil)))
	case "SKILLS_LOOP_START":
		ex.processSkillsLoop(ex.extractUpToMarker("SKILLS_LOOP_END"))
	case "SPELLS_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(gurps.CountNodes(ex.entity.Spells, true, nil)))
	case "SPELLS_LOOP_START":
		ex.processSpellsLoop(ex.extractUpToMarker("SPELLS_LOOP_END"))
	case "MELEE_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(len(ex.weapons(true))))
	case "HIERARCHICAL_MELEE_LOOP_COUNT":
		list, _ := ex.hierarchicalWeapons(true)
		ex.writeEncodedText(strconv.Itoa(len(list)))
	case "MELEE_LOOP_START":
		ex.processWeaponLoop(ex.extractUpToMarker("MELEE_LOOP_END"), true, false)
	case "HIERARCHICAL_MELEE_LOOP_START":
		ex.processWeaponLoop(ex.extractUpToMarker("HIERARCHICAL_MELEE_LOOP_END"), true, true)
	case "RANGED_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(len(ex.weapons(false))))
	case "HIERARCHICAL_RANGED_LOOP_COUNT":
		list, _ := ex.hierarchicalWeapons(false)
		ex.writeEncodedText(strconv.Itoa(len(list)))
	case "RANGED_LOOP_START":
		ex.processWeaponLoop(ex.extractUpToMarker("RANGED_LOOP_END"), false, false)
	case "HIERARCHICAL_RANGED_LOOP_START":
		ex.processWeaponLoop(ex.extractUpToMarker("HIERARCHICAL_RANGED_LOOP_END"), false, true)
	case "EQUIPMENT_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(gurps.CountNodes(ex.entity.CarriedEquipment, true, ex.includeByEquipmentTags)))
	case "EQUIPMENT_LOOP_START":
		ex.processEquipmentLoop(ex.extractUpToMarker("EQUIPMENT_LOOP_END"), true)
	case "OTHER_EQUIPMENT_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(gurps.CountNodes(ex.entity.OtherEquipment, true, ex.includeByEquipmentTags)))
	case "OTHER_EQUIPMENT_LOOP_START":
		ex.processEquipmentLoop(ex.extractUpToMarker("OTHER_EQUIPMENT_LOOP_END"), false)
	case "NOTES_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(gurps.CountNodes(ex.entity.Notes, false, nil)))
	case "NOTES_LOOP_START":
		ex.processNotesLoop(ex.extractUpToMarker("NOTES_LOOP_END"))
	case "REACTION_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(countConditionalModifiers(ex.entity.Reactions())))
	case "REACTION_LOOP_START":
		ex.processConditionalModifiersLoop(ex.entity.Reactions(), ex.extractUpToMarker("REACTION_LOOP_END"))
	case "CONDITIONAL_MODIFIERS_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(countConditionalModifiers(ex.entity.ConditionalModifiers())))
	case "CONDITIONAL_MODIFIERS_LOOP_START":
		ex.processConditionalModifiersLoop(ex.entity.ConditionalModifiers(), ex.extractUpToMarker("CONDITIONAL_MODIFIERS_LOOP_END"))
	case "PRIMARY_ATTRIBUTE_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(len(ex.attributeDefsOfKind(gurps.PrimaryAttrKind))))
	case "PRIMARY_ATTRIBUTE_LOOP_START":
		ex.processAttributesLoop(ex.extractUpToMarker("PRIMARY_ATTRIBUTE_LOOP_END"), gurps.PrimaryAttrKind)
	case "SECONDARY_ATTRIBUTE_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(len(ex.attributeDefsOfKind(gurps.SecondaryAttrKind))))
	case "SECONDARY_ATTRIBUTE_LOOP_START":
		ex.processAttributesLoop(ex.extractUpToMarker("SECONDARY_ATTRIBUTE_LOOP_END"), gurps.SecondaryAttrKind)
	case "POINT_POOL_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(len(ex.attributeDefsOfKind(gurps.PoolAttrKind))))
	case "POINT_POOL_LOOP_START":
		ex.processPointPoolLoop(ex.extractUpToMarker("POINT_POOL_LOOP_END"))
	case "CONTINUE_ID", "CAMPAIGN", "OPTIONS_CODE":
		// No-op
	default:
		switch {
		case strings.HasPrefix(key, "ONLY_CATEGORIES_"):
			splitIntoMap(key, "ONLY_CATEGORIES_", ex.onlyTags)
		case strings.HasPrefix(key, "ONLY_TAGS_"):
			splitIntoMap(key, "ONLY_TAGS_", ex.onlyTags)
		case strings.HasPrefix(key, "EXCLUDE_CATEGORIES_"):
			splitIntoMap(key, "EXCLUDE_CATEGORIES_", ex.excludedTags)
		case strings.HasPrefix(key, "EXCLUDE_TAGS_"):
			splitIntoMap(key, "EXCLUDE_TAGS_", ex.excludedTags)
		case strings.HasPrefix(key, "COLOR_"):
			ex.handleColor(key)
		default:
			attrKey := strings.ToLower(key)
			if attr, ok := ex.entity.Attributes.Set[attrKey]; ok {
				if def := attr.AttributeDef(); def != nil {
					ex.writeEncodedText(attr.Maximum().String())
					return nil
				}
			}
			// A suffix that matches but whose remaining text isn't an attribute ID falls through to the next
			// candidate, so an attribute whose own ID ends with one of these suffixes still resolves.
			for _, one := range attributeKeySuffixes {
				if !strings.HasSuffix(attrKey, one.suffix) {
					continue
				}
				if attr, ok := ex.entity.Attributes.Set[attrKey[:len(attrKey)-len(one.suffix)]]; ok {
					if def := attr.AttributeDef(); def != nil {
						ex.writeEncodedText(one.value(attr, def))
						return nil
					}
				}
			}
			ex.unidentifiedKey(key)
		}
	}
	return nil
}

func (ex *legacyExporter) unidentifiedKey(key string) {
	ex.writeEncodedText(fmt.Sprintf(`Unidentified key: %q`, key))
}

// writeAttribute writes the value that value gives for the attribute with the given ID, or nothing when the sheet's
// attribute set has no such attribute.
func (ex *legacyExporter) writeAttribute(attrID string, value func(*gurps.Attribute) fxp.Int) {
	if attr, ok := ex.entity.Attributes.Set[attrID]; ok && attr.AttributeDef() != nil {
		ex.writeEncodedText(value(attr).String())
	}
}

// writePoolThreshold writes the value of the pool's threshold with the given state, or nothing when the pool or the
// threshold is missing.
func (ex *legacyExporter) writePoolThreshold(attrID, state string) {
	if value := ex.entity.Attributes.PoolThreshold(attrID, state); value != fxp.Min {
		ex.writeEncodedText(value.String())
	}
}

func splitIntoMap(in, prefix string, m map[string]bool) {
	for one := range strings.SplitSeq(in[len(prefix):], "_") {
		if one != "" {
			m[one] = true
		}
	}
}

// extractUpToMarker returns the top-level template text between the current position and the next occurrence of
// marker, advancing the position past the marker.
func (ex *legacyExporter) extractUpToMarker(marker string) []byte {
	var buffer []byte
	buffer, ex.pos = ex.subBufferExtractUpToMarker(marker, ex.template, ex.pos)
	return buffer
}

func (ex *legacyExporter) writeEncodedText(text string) {
	if ex.encodeText {
		for _, ch := range text {
			switch ch {
			case '<':
				ex.out.WriteString("&lt;")
			case '>':
				ex.out.WriteString("&gt;")
			case '&':
				ex.out.WriteString("&amp;")
			case '"':
				ex.out.WriteString("&quot;")
			case '\'':
				ex.out.WriteString("&apos;")
			case '\n':
				ex.out.WriteString("<br>")
			default:
				if ch >= ' ' && ch <= '~' {
					ex.out.WriteRune(ch)
				} else {
					ex.out.WriteString("&#")
					ex.out.WriteString(strconv.Itoa(int(ch)))
					ex.out.WriteByte(';')
				}
			}
		}
	} else {
		ex.out.WriteString(text)
	}
}

// writeTraitLoopCount writes the number of traits the matching trait loop will visit: enabled traits, descending into
// containers, that f accepts.
func (ex *legacyExporter) writeTraitLoopCount(f func(*gurps.Trait) bool) {
	ex.writeEncodedText(strconv.Itoa(gurps.CountNodes(ex.entity.Traits, true, f)))
}

func (ex *legacyExporter) includeByTags(tags []string) bool {
	for cat := range ex.onlyTags {
		if gurps.HasTag(cat, tags) {
			return true
		}
	}
	if len(ex.onlyTags) != 0 {
		return false
	}
	for cat := range ex.excludedTags {
		if gurps.HasTag(cat, tags) {
			return false
		}
	}
	return true
}

func (ex *legacyExporter) includeByTraitTags(t *gurps.Trait) bool {
	return ex.includeByTags(t.Tags)
}

func (ex *legacyExporter) includeByEquipmentTags(eqp *gurps.Equipment) bool {
	return ex.includeByTags(eqp.Tags)
}

func (ex *legacyExporter) includeAdvantages(t *gurps.Trait) bool {
	return t.ClassifyingPoints() > fxp.One && ex.includeByTraitTags(t)
}

func (ex *legacyExporter) includePerks(t *gurps.Trait) bool {
	return t.ClassifyingPoints() == fxp.One && ex.includeByTraitTags(t)
}

func (ex *legacyExporter) includeAdvantagesAndPerks(t *gurps.Trait) bool {
	return t.ClassifyingPoints() > 0 && ex.includeByTraitTags(t)
}

func (ex *legacyExporter) includeDisadvantages(t *gurps.Trait) bool {
	return t.ClassifyingPoints() < -fxp.One && ex.includeByTraitTags(t)
}

func (ex *legacyExporter) includeQuirks(t *gurps.Trait) bool {
	return t.ClassifyingPoints() == -fxp.One && ex.includeByTraitTags(t)
}

func (ex *legacyExporter) includeDisadvantagesAndQuirks(t *gurps.Trait) bool {
	return t.ClassifyingPoints() < 0 && ex.includeByTraitTags(t)
}

func (ex *legacyExporter) includeLanguages(t *gurps.Trait) bool {
	return gurps.HasTag("Language", t.Tags) && ex.includeByTraitTags(t)
}

func (ex *legacyExporter) includeCulturalFamiliarities(t *gurps.Trait) bool {
	return strings.HasPrefix(strings.ToLower(t.NameWithReplacements()), "cultural familiarity (") &&
		ex.includeByTraitTags(t)
}

func (ex *legacyExporter) processEncumbranceLoop(buffer []byte) {
	for _, enc := range encumbrance.Levels {
		ex.processBuffer(buffer, func(key string, _ []byte, index int) int {
			switch key {
			case "CURRENT_MARKER":
				if enc == ex.entity.EncumbranceLevel(false) {
					ex.writeEncodedText("current")
				}
			case "CURRENT_MARKER_1":
				if enc == ex.entity.EncumbranceLevel(false) {
					ex.writeEncodedText("1")
				}
			case "CURRENT_MARKER_BULLET":
				if enc == ex.entity.EncumbranceLevel(false) {
					ex.writeEncodedText("•")
				}
			case "LEVEL":
				if enc == ex.entity.EncumbranceLevel(false) {
					ex.writeEncodedText("• ")
				}
				fallthrough
			case "LEVEL_NO_MARKER":
				ex.writeEncodedText(fmt.Sprintf("%s (%s)", enc.String(), (-enc.Penalty()).String()))
			case "LEVEL_ONLY":
				ex.writeEncodedText((-enc.Penalty()).String())
			case "MAX_LOAD":
				ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(ex.entity.MaximumCarry(enc)))
			case "MOVE":
				ex.writeEncodedText(strconv.Itoa(ex.entity.Move(enc)))
			case "DODGE":
				ex.writeEncodedText(strconv.Itoa(ex.entity.Dodge(enc)))
			default:
				ex.unidentifiedKey(key)
			}
			return index
		})
	}
}

func (ex *legacyExporter) processHitLocationLoop(buffer []byte) {
	for i, location := range ex.entity.SheetSettings.BodyType.Locations {
		ex.processBuffer(buffer, func(key string, _ []byte, index int) int {
			switch key {
			case idExportKey:
				ex.writeEncodedText(strconv.Itoa(i))
			case "ROLL":
				ex.writeEncodedText(location.RollRange)
			case "WHERE":
				ex.writeEncodedText(location.TableName)
			case "PENALTY":
				ex.writeEncodedText(strconv.Itoa(location.HitPenalty))
			case "DR":
				ex.writeEncodedText(location.DisplayDR(ex.entity, nil))
			case "DR_TOOLTIP":
				var tooltip xbytes.InsertBuffer
				location.DisplayDR(ex.entity, &tooltip)
				ex.writeEncodedText(tooltip.String())
			case "EQUIPMENT":
				ex.writeEncodedText(strings.Join(ex.hitLocationEquipment(location), ", "))
			case "EQUIPMENT_FORMATTED":
				for _, one := range ex.hitLocationEquipment(location) {
					ex.out.WriteString("<p>")
					ex.writeEncodedText(one)
					ex.out.WriteString("</p>\n")
				}
			default:
				ex.unidentifiedKey(key)
			}
			return index
		})
	}
}

// hitLocationEquipment returns the names of the carried, really-equipped pieces of equipment that grant DR to the given
// hit location, in the order they appear in the carried equipment list and each named at most once. What counts as
// granting DR mirrors how the DR printed for the location is arrived at (see gurps.Entity.AddDRBonusesFor), so that the
// two agree:
//
//   - The DR bonuses of an item's enabled, non-container modifiers count alongside the item's own, subject to the
//     item's switch, exactly as when the entity collects features (see gurps.Entity.processFeatures), so armor that
//     reaches the location only through a modifier -- a hood adding DR to the skull, say -- is listed.
//   - A bonus naming the "all" location covers every location this is called for, since the hit location loop visits
//     only the top-level locations of the body (see processHitLocationLoop).
//   - A "this armor" DR bonus (one naming no locations) needs no examination of its own, since it reaches exactly the
//     locations named by the item's and its enabled modifiers' located DR bonuses (see
//     gurps.Entity.expandThisArmorDRBonus), all of which are already scanned here.
func (ex *legacyExporter) hitLocationEquipment(location *gurps.HitLocation) []string {
	var list []string
	gurps.Traverse(func(eqp *gurps.Equipment) bool {
		if !eqp.ReallyEquipped() {
			return false
		}
		grantsDR := drBonusCoversLocation(eqp.Features, eqp.SwitchedOn, location.LocID) ||
			gurps.AnyEnabledNonContainerModifier(eqp.Modifiers, func(mod *gurps.EquipmentModifier) bool {
				return drBonusCoversLocation(mod.Features, eqp.SwitchedOn, location.LocID)
			})
		if grantsDR {
			list = append(list, eqp.NameWithReplacements())
		}
		return false
	}, false, false, ex.entity.CarriedEquipment...)
	return list
}

// drBonusCoversLocation returns true if any of the given features that is active for an owner whose switch is in the
// given state is a DR bonus naming the given hit location ID, either explicitly or via the "all" location. The switch
// is applied here rather than via gurps.Features.Active, since this runs once per hit location for every piece of
// equipment during an export and gurps.Features.Active allocates whenever it has something to filter out.
func drBonusCoversLocation(features gurps.Features, switchedOn bool, locID string) bool {
	for _, f := range features {
		if f.IsSwitchable() && !switchedOn {
			continue
		}
		if bonus, ok := f.(*gurps.DRBonus); ok {
			for _, loc := range bonus.Locations {
				if loc == gurps.AllID || strings.EqualFold(loc, locID) {
					return true
				}
			}
		}
	}
	return false
}

// legacyNodeKeys supplies what processLegacyNodeKey needs from a node beyond the methods every gurps.Node has. A nil
// func marks a key family the node type doesn't support, leaving those keys to be reported as unidentified.
type legacyNodeKeys struct {
	// containerType is what the TYPE key emits for a container node, defaulting to "GROUP" when empty.
	containerType string
	// pageRef is the node's page reference, emitted by the REF key.
	pageRef string
	// satisfied returns whether the node's prerequisites are satisfied. Nil for node types without prerequisites, which
	// have no SATISFIED key and are never flagged by STYLE_INDENT_WARNING.
	satisfied func() bool
	// notes returns the node's notes, used by the DESCRIPTION* keys.
	notes func() string
	// modifierNotes returns the node's modifier notes, used by the DESCRIPTION and DESCRIPTION_MODIFIER_NOTES* keys.
	modifierNotes func() string
	// modifierNotesFor returns the local notes of the node's active modifier with the given name, used by the
	// MODIFIER_NOTES_FOR_* keys.
	modifierNotesFor func(name string) string
}

// legacyExportNode adds to gurps.Node the Depth method processLegacyNodeKey needs.
type legacyExportNode[T gurps.Node[T]] interface {
	gurps.Node[T]
	Depth() int
}

// processLegacyNodeKey handles the export keys shared by the trait, skill, spell, equipment and note loops, returning
// false if the key is not one of them.
func processLegacyNodeKey[T legacyExportNode[T]](ex *legacyExporter, key string, node T, keys *legacyNodeKeys) bool {
	switch key {
	case idExportKey:
		ex.writeEncodedText(string(node.ID()))
	case parentIDExportKey:
		var zero T
		if parent := node.Parent(); parent != zero {
			ex.writeEncodedText(string(parent.ID()))
		}
	case typeExportKey:
		switch {
		case !node.Container():
			ex.writeEncodedText("ITEM")
		case keys.containerType != "":
			ex.writeEncodedText(keys.containerType)
		default:
			ex.writeEncodedText("GROUP")
		}
	case descriptionExportKey:
		if keys.notes == nil {
			return false
		}
		ex.writeEncodedText(node.String())
		if keys.modifierNotes != nil {
			ex.writeNote(keys.modifierNotes())
		}
		ex.writeNote(keys.notes())
	case descriptionPrimaryExportKey:
		if keys.notes == nil {
			return false
		}
		ex.writeEncodedText(node.String())
	case refExportKey:
		ex.writeEncodedText(keys.pageRef)
	case styleIndentWarningExportKey:
		ex.handleStyleIndentWarning(node.Depth(), keys.satisfied == nil || keys.satisfied())
	case satisfiedExportKey:
		if keys.satisfied == nil {
			return false
		}
		ex.handleSatisfied(keys.satisfied())
	default:
		switch {
		case strings.HasPrefix(key, "DESCRIPTION_MODIFIER_NOTES"):
			if keys.modifierNotes == nil {
				return false
			}
			ex.writeWithOptionalParens(key, keys.modifierNotes())
		case strings.HasPrefix(key, "DESCRIPTION_NOTES"):
			if keys.notes == nil {
				return false
			}
			ex.writeWithOptionalParens(key, keys.notes())
		case strings.HasPrefix(key, "MODIFIER_NOTES_FOR_"):
			if keys.modifierNotesFor == nil {
				return false
			}
			ex.writeEncodedText(keys.modifierNotesFor(key[len("MODIFIER_NOTES_FOR_"):]))
		case strings.HasPrefix(key, "DEPTHx"):
			ex.handlePrefixDepth(key, node.Depth())
		default:
			return false
		}
	}
	return true
}

func (ex *legacyExporter) processTraitLoop(buffer []byte, f func(*gurps.Trait) bool) {
	gurps.Traverse(func(t *gurps.Trait) bool {
		if f(t) {
			keys := legacyNodeKeys{
				containerType: strings.ToUpper(t.ContainerType.Key()),
				pageRef:       t.PageRef,
				satisfied:     func() bool { return t.UnsatisfiedReason == "" },
				notes:         t.Notes,
				modifierNotes: t.ModifierNotes,
				modifierNotesFor: func(name string) string {
					if mod := t.ActiveModifierFor(name); mod != nil {
						return mod.LocalNotesWithReplacements()
					}
					return ""
				},
			}
			ex.processBuffer(buffer, func(key string, _ []byte, index int) int {
				switch key {
				case pointsExportKey:
					ex.writeEncodedText(t.AdjustedPoints(nil).String())
				case "DESCRIPTION_USER":
					ex.writeEncodedText(t.UserDescWithReplacements())
				case "DESCRIPTION_USER_FORMATTED":
					ex.writeParagraphs(t.UserDescWithReplacements())
				default:
					if !processLegacyNodeKey(ex, key, t, &keys) {
						ex.unidentifiedKey(key)
					}
				}
				return index
			})
		}
		return false
	}, true, false, ex.entity.Traits...)
	ex.onlyTags = make(map[string]bool)
	ex.excludedTags = make(map[string]bool)
}

func (ex *legacyExporter) processSkillsLoop(buffer []byte) {
	gurps.Traverse(func(s *gurps.Skill) bool {
		keys := legacyNodeKeys{
			pageRef:       s.PageRef,
			satisfied:     func() bool { return s.UnsatisfiedReason == "" },
			notes:         s.Notes,
			modifierNotes: s.ModifierNotes,
		}
		ex.processBuffer(buffer, func(key string, _ []byte, index int) int {
			switch key {
			case pointsExportKey:
				ex.writeEncodedText(s.PointsCost().String())
			case "SL":
				ex.writeEncodedText(s.CalculateLevel(nil).LevelAsString(s.Container()))
			case "RSL":
				ex.writeEncodedText(s.RelativeLevel())
			case "DIFFICULTY":
				if !s.Container() {
					ex.writeEncodedText(s.Difficulty.Description(gurps.EntityFromNode(s)))
				}
			default:
				if !processLegacyNodeKey(ex, key, s, &keys) {
					ex.unidentifiedKey(key)
				}
			}
			return index
		})
		return false
	}, true, false, ex.entity.Skills...)
}

func (ex *legacyExporter) processSpellsLoop(buffer []byte) {
	gurps.Traverse(func(s *gurps.Spell) bool {
		keys := legacyNodeKeys{
			pageRef:   s.PageRef,
			satisfied: func() bool { return s.UnsatisfiedReason == "" },
			notes: func() string {
				notes := s.Notes()
				if rituals := s.Rituals(); rituals != "" {
					if strings.TrimSpace(notes) != "" {
						notes += "; "
					}
					notes += rituals
				}
				return notes
			},
			modifierNotes: s.ModifierNotes,
		}
		ex.processBuffer(buffer, func(key string, _ []byte, index int) int {
			switch key {
			case pointsExportKey:
				ex.writeEncodedText(s.PointsCost().String())
			case descriptionExportKey:
				ex.writeEncodedText(s.String())
				ex.writeNote(s.ModifierNotes())
				ex.writeNote(s.Notes())
				ex.writeNote(s.Rituals())
			case "SL":
				ex.writeEncodedText(s.CalculateLevel().LevelAsString(s.Container()))
			case "RSL":
				ex.writeEncodedText(s.RelativeLevel())
			case "DIFFICULTY":
				if !s.Container() {
					ex.writeEncodedText(s.Difficulty.Description(gurps.EntityFromNode(s)))
				}
			case "CLASS":
				ex.writeEncodedText(s.ClassWithReplacements())
			case "COLLEGE":
				ex.writeEncodedText(strings.Join(s.CollegeWithReplacements(), ", "))
			case "MANA_CAST":
				ex.writeEncodedText(s.CastingCostWithReplacements())
			case "MANA_MAINTAIN":
				ex.writeEncodedText(s.MaintenanceCostWithReplacements())
			case "TIME_CAST":
				ex.writeEncodedText(s.CastingTimeWithReplacements())
			case "DURATION":
				ex.writeEncodedText(s.DurationWithReplacements())
			case "RESIST":
				ex.writeEncodedText(s.ResistWithReplacements())
			default:
				if !processLegacyNodeKey(ex, key, s, &keys) {
					ex.unidentifiedKey(key)
				}
			}
			return index
		})
		return false
	}, true, false, ex.entity.Spells...)
}

func (ex *legacyExporter) processEquipmentLoop(buffer []byte, carried bool) {
	var eqpList []*gurps.Equipment
	if carried {
		eqpList = ex.entity.CarriedEquipment
	} else {
		eqpList = ex.entity.OtherEquipment
	}
	gurps.Traverse(func(eqp *gurps.Equipment) bool {
		if ex.includeByEquipmentTags(eqp) {
			keys := legacyNodeKeys{
				containerType: strings.ToUpper(eqp.ContainerType.Key()),
				pageRef:       eqp.PageRef,
				satisfied:     func() bool { return eqp.UnsatisfiedReason == "" },
				notes:         eqp.Notes,
				modifierNotes: eqp.ModifierNotes,
				modifierNotesFor: func(name string) string {
					if mod := eqp.ActiveModifierFor(name); mod != nil {
						return mod.LocalNotesWithReplacements()
					}
					return ""
				},
			}
			ex.processBuffer(buffer, func(key string, _ []byte, index int) int {
				switch key {
				case "STATE":
					switch {
					case !carried:
						ex.writeEncodedText("-")
					case eqp.ReallyEquipped():
						ex.writeEncodedText("E")
					default:
						ex.writeEncodedText("C")
					}
				case "EQUIPPED":
					if carried && eqp.ReallyEquipped() {
						ex.writeEncodedText("✓")
					}
				case "EQUIPPED_FA":
					if carried && eqp.ReallyEquipped() {
						ex.out.WriteString(`<i class="fas fa-check-circle"></i>`)
					}
				case "EQUIPPED_NUM":
					if carried && eqp.ReallyEquipped() {
						ex.writeEncodedText("1")
					} else {
						ex.writeEncodedText("0")
					}
				case "CARRIED_STATUS":
					switch {
					case !carried:
						ex.writeEncodedText("0")
					case eqp.ReallyEquipped():
						ex.writeEncodedText("2")
					default:
						ex.writeEncodedText("1")
					}
				// A group has no quantity, value or weight of its own, so these are left empty for one, as its row in
				// the list leaves them.
				case "QTY":
					if !eqp.IsGroup() {
						ex.writeEncodedText(eqp.Quantity.String())
					}
				case "COST":
					if !eqp.IsGroup() {
						ex.writeEncodedText(eqp.AdjustedValue().String())
					}
				case weightExportKey:
					if !eqp.IsGroup() {
						ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(eqp.AdjustedWeight(false, ex.entity.SheetSettings.DefaultWeightUnits)))
					}
				case "COST_SUMMARY":
					ex.writeEncodedText(eqp.ExtendedValue().String())
				case "WEIGHT_SUMMARY":
					ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(eqp.ExtendedWeight(false, ex.entity.SheetSettings.DefaultWeightUnits)))
				case "WEIGHT_RAW":
					if !eqp.IsGroup() {
						ex.writeEncodedText(fxp.Int(eqp.AdjustedWeight(false, ex.entity.SheetSettings.DefaultWeightUnits)).String())
					}
				case techLevelExportKey:
					ex.writeEncodedText(eqp.TechLevel)
				case "LEGALITY_CLASS", "LC":
					ex.writeEncodedText(eqp.LegalityClass)
				case "TAGS", "CATEGORIES":
					ex.writeEncodedText(gurps.CombineTags(eqp.Tags))
				case "LOCATION":
					parent := eqp.Parent()
					if parent != nil {
						ex.writeEncodedText(parent.NameWithReplacements())
					}
				case "USES":
					ex.writeEncodedText(strconv.Itoa(eqp.ResolvedUses()))
				case "MAX_USES":
					ex.writeEncodedText(strconv.Itoa(eqp.ResolvedMaxUses()))
				default:
					if !processLegacyNodeKey(ex, key, eqp, &keys) {
						ex.unidentifiedKey(key)
					}
				}
				return index
			})
		}
		return false
	}, true, false, eqpList...)
	ex.onlyTags = make(map[string]bool)
	ex.excludedTags = make(map[string]bool)
}

func (ex *legacyExporter) processNotesLoop(buffer []byte) {
	gurps.Traverse(func(n *gurps.Note) bool {
		keys := legacyNodeKeys{
			pageRef: n.PageRef,
		}
		ex.processBuffer(buffer, func(key string, _ []byte, index int) int {
			switch key {
			case "NOTE":
				ex.writeEncodedText(n.String())
			case "NOTE_FORMATTED":
				ex.writeParagraphs(n.String())
			default:
				if !processLegacyNodeKey(ex, key, n, &keys) {
					ex.unidentifiedKey(key)
				}
			}
			return index
		})
		return false
	}, false, false, ex.entity.Notes...)
}

// processConditionalModifiersLoop writes the modifiers out flat: the group containers are skipped and the modifiers
// they hold take their place, each able to name its group, so that templates written before groups existed keep
// working.
func (ex *legacyExporter) processConditionalModifiersLoop(list []*gurps.ConditionalModifier, buffer []byte) {
	i := 0
	gurps.Traverse(func(one *gurps.ConditionalModifier) bool {
		ex.processBuffer(buffer, func(key string, _ []byte, index int) int {
			switch key {
			case idExportKey:
				ex.writeEncodedText(strconv.Itoa(i))
			case "MODIFIER":
				ex.writeEncodedText(one.Total().StringWithSign())
			case "SITUATION":
				ex.writeEncodedText(one.From)
			case "GROUP":
				ex.writeEncodedText(one.GroupName())
			default:
				ex.unidentifiedKey(key)
			}
			return index
		})
		i++
		return false
	}, false, true, list...)
}

// countConditionalModifiers returns the number of rows the modifier loops will write: the modifiers themselves, since
// the group containers are not written out.
func countConditionalModifiers(list []*gurps.ConditionalModifier) int {
	return gurps.CountNodes(list, false, func(one *gurps.ConditionalModifier) bool { return !one.Container() })
}

// attributeDefsOfKind returns the attribute definitions (excluding separators) that resolve to the given kind and have
// a corresponding attribute on the entity, in sheet order.
func (ex *legacyExporter) attributeDefsOfKind(kind int) []*gurps.AttributeDef {
	var defs []*gurps.AttributeDef
	for _, def := range ex.entity.SheetSettings.Attributes.List(true) {
		if def.Kind(ex.entity) == kind {
			if _, ok := ex.entity.Attributes.Set[def.DefID]; ok {
				defs = append(defs, def)
			}
		}
	}
	return defs
}

// processAttributeKey handles the keys shared by the primary, secondary and point pool attribute loops, returning false
// if the key was not one of them.
func (ex *legacyExporter) processAttributeKey(key string, def *gurps.AttributeDef, attr *gurps.Attribute) bool {
	switch key {
	case idExportKey:
		ex.writeEncodedText(def.DefID)
	case nameExportKey:
		ex.writeEncodedText(def.ResolveName())
	case "FULL_NAME":
		ex.writeEncodedText(def.ResolveFullName())
	case "COMBINED_NAME":
		ex.writeEncodedText(def.CombinedName())
	case "POINTS":
		ex.writeEncodedText(attr.PointCost().String())
	default:
		return false
	}
	return true
}

func (ex *legacyExporter) processAttributesLoop(buffer []byte, kind int) {
	for _, def := range ex.attributeDefsOfKind(kind) {
		attr := ex.entity.Attributes.Set[def.DefID]
		ex.processBuffer(buffer, func(key string, _ []byte, index int) int {
			switch {
			case ex.processAttributeKey(key, def, attr):
			case key == "VALUE":
				ex.writeEncodedText(attr.Maximum().String())
			case key == "CURRENT":
				ex.writeEncodedText(attr.Current().String())
			default:
				ex.unidentifiedKey(key)
			}
			return index
		})
	}
}

func (ex *legacyExporter) processPointPoolLoop(buffer []byte) {
	for _, def := range ex.attributeDefsOfKind(gurps.PoolAttrKind) {
		attr := ex.entity.Attributes.Set[def.DefID]
		ex.processBuffer(buffer, func(key string, _ []byte, index int) int {
			switch {
			case ex.processAttributeKey(key, def, attr):
			case key == "CURRENT":
				ex.writeEncodedText(attr.Current().String())
			case key == "MAXIMUM":
				ex.writeEncodedText(attr.Maximum().String())
			default:
				ex.unidentifiedKey(key)
			}
			return index
		})
	}
}

// weaponKeyFunc is the signature shared by the melee and ranged key handlers: it handles one key for the weapon at
// currentID, whose attack modes (if the loop is hierarchical) are attackModes, and returns the index in buf to resume
// scanning from.
type weaponKeyFunc func(key string, currentID int, w *gurps.Weapon, attackModes []*gurps.Weapon, buf []byte, index int) int

// weapons returns the melee or ranged weapons the flat loops iterate over, honoring the show-all-weapons setting.
func (ex *legacyExporter) weapons(melee bool) []*gurps.Weapon {
	return ex.entity.Weapons(melee, ex.entity.SheetSettings.ShowAllWeapons, true)
}

// processWeaponLoop runs a loop body once per melee or ranged weapon. A hierarchical loop visits each distinct weapon
// once and makes its attack modes available to the ATTACK_MODES_* keys; a flat loop visits every attack mode as its
// own weapon.
func (ex *legacyExporter) processWeaponLoop(buffer []byte, melee, hierarchical bool) {
	keys := ex.processRangedKeys
	if melee {
		keys = ex.processMeleeKeys
	}
	var list []*gurps.Weapon
	var attackModes map[string][]*gurps.Weapon
	if hierarchical {
		list, attackModes = ex.hierarchicalWeapons(melee)
	} else {
		list = ex.weapons(melee)
	}
	for i, w := range list {
		var modes []*gurps.Weapon
		if hierarchical {
			modes = attackModes[w.String()]
		}
		ex.processBuffer(buffer, func(key string, buf []byte, index int) int {
			return keys(key, i, w, modes, buf, index)
		})
	}
}

// hierarchicalWeapons returns the weapons of the requested type collapsed down to one entry per distinct weapon, along
// with a map from each weapon's description to all of its attack modes. This is what the hierarchical loops iterate,
// so the matching loop-count keys must report the length of this list rather than the total number of attack modes.
func (ex *legacyExporter) hierarchicalWeapons(melee bool) (list []*gurps.Weapon, attackModes map[string][]*gurps.Weapon) {
	attackModes = make(map[string][]*gurps.Weapon)
	for _, w := range ex.weapons(melee) {
		key := w.String()
		attackModes[key] = append(attackModes[key], w)
	}
	list = make([]*gurps.Weapon, 0, len(attackModes))
	for _, v := range attackModes {
		list = append(list, v[0])
	}
	slices.SortFunc(list, func(a, b *gurps.Weapon) int { return a.Compare(b) })
	return list, attackModes
}

// processAttackModes handles the ATTACK_MODES_LOOP_COUNT and ATTACK_MODES_LOOP_START keys shared by the melee and
// ranged key handlers, returning the index to resume scanning from and false if the key was not one of them. Each
// attack mode's body is dispatched through keys, so that a melee weapon's modes see the melee keys and a ranged
// weapon's the ranged ones.
func (ex *legacyExporter) processAttackModes(key string, attackModes []*gurps.Weapon, buf []byte, index int, keys weaponKeyFunc) (int, bool) {
	switch key {
	case "ATTACK_MODES_LOOP_COUNT":
		ex.writeEncodedText(strconv.Itoa(len(attackModes)))
	case "ATTACK_MODES_LOOP_START":
		if len(attackModes) == 0 {
			ex.unidentifiedKey(key)
			break
		}
		buf, index = ex.subBufferExtractUpToMarker("ATTACK_MODES_LOOP_END", buf, index)
		for i, mode := range attackModes {
			ex.processBuffer(buf, func(key string, innerBuf []byte, innerIndex int) int {
				return keys(key, i, mode, nil, innerBuf, innerIndex)
			})
		}
	default:
		return index, false
	}
	return index, true
}

func (ex *legacyExporter) processMeleeKeys(key string, currentID int, w *gurps.Weapon, attackModes []*gurps.Weapon, buf []byte, index int) int {
	switch key {
	case "PARRY":
		ex.writeEncodedText(w.ResolvedParry(nil).String())
	case "BLOCK":
		ex.writeEncodedText(w.ResolvedBlock(nil).String())
	case "REACH":
		ex.writeEncodedText(w.ResolvedReach(nil).String())
	default:
		var handled bool
		if index, handled = ex.processAttackModes(key, attackModes, buf, index, ex.processMeleeKeys); !handled {
			ex.processWeaponKeys(key, currentID, w)
		}
	}
	return index
}

func (ex *legacyExporter) processRangedKeys(key string, currentID int, w *gurps.Weapon, attackModes []*gurps.Weapon, buf []byte, index int) int {
	switch key {
	case "BULK":
		ex.writeEncodedText(w.ResolvedBulk(nil).String())
	case "ACCURACY":
		ex.writeEncodedText(w.ResolvedAccuracy(nil).String())
	case "RANGE":
		ex.writeEncodedText(w.ResolvedRange(nil).String(true))
	case "ROF":
		ex.writeEncodedText(w.ResolvedRateOfFire(nil).String())
	case "SHOTS":
		ex.writeEncodedText(w.ResolvedShots(nil).String())
	case "RECOIL":
		ex.writeEncodedText(w.ResolvedRecoil(nil).String())
	default:
		var handled bool
		if index, handled = ex.processAttackModes(key, attackModes, buf, index, ex.processRangedKeys); !handled {
			ex.processWeaponKeys(key, currentID, w)
		}
	}
	return index
}

func (ex *legacyExporter) processWeaponKeys(key string, currentID int, w *gurps.Weapon) {
	switch key {
	case idExportKey:
		ex.writeEncodedText(strconv.Itoa(currentID))
	case descriptionExportKey:
		ex.writeEncodedText(w.String())
		ex.writeNote(w.Notes())
	case descriptionPrimaryExportKey:
		ex.writeEncodedText(w.String())
	case "USAGE":
		ex.writeEncodedText(w.UsageWithReplacements())
	case "LEVEL":
		ex.writeEncodedText(w.SkillLevel(nil).String())
	case "DAMAGE":
		ex.writeEncodedText(w.Damage.ResolvedDamage(nil))
	case "UNMODIFIED_DAMAGE":
		ex.writeEncodedText(w.Damage.String())
	case "STRENGTH":
		ex.writeEncodedText(w.ResolvedStrength(nil).String())
	case "WEAPON_STRENGTH":
		st := w.ResolvedStrength(nil).Min
		if st > 0 {
			ex.writeEncodedText(st.String())
		}
	case "COST":
		if eqp, ok := w.Owner.(*gurps.Equipment); ok {
			ex.writeEncodedText(eqp.AdjustedValue().String())
		}
	case "LEGALITY_CLASS", "LC":
		if eqp, ok := w.Owner.(*gurps.Equipment); ok {
			ex.writeEncodedText(eqp.LegalityClass)
		}
	case techLevelExportKey:
		if eqp, ok := w.Owner.(*gurps.Equipment); ok {
			ex.writeEncodedText(eqp.TechLevel)
		}
	case weightExportKey:
		if eqp, ok := w.Owner.(*gurps.Equipment); ok {
			ex.writeEncodedText(ex.entity.SheetSettings.DefaultWeightUnits.Format(eqp.AdjustedWeight(false, ex.entity.SheetSettings.DefaultWeightUnits)))
		}
	case "AMMO":
		if eqp, ok := w.Owner.(*gurps.Equipment); ok {
			ex.writeEncodedText(ex.ammoFor(eqp).String())
		}
	default:
		switch {
		case strings.HasPrefix(key, "DESCRIPTION_NOTES"):
			ex.writeWithOptionalParens(key, w.Notes())
		default:
			ex.unidentifiedKey(key)
		}
	}
}

func (ex *legacyExporter) ammoFor(weaponEqp *gurps.Equipment) fxp.Int {
	uses := ""
	for _, cat := range weaponEqp.TagList() {
		if strings.HasPrefix(strings.ToLower(cat), "usesammotype:") {
			uses = strings.ReplaceAll(cat[len("usesammotype:"):], " ", "")
			break
		}
	}
	if uses == "" {
		return 0
	}
	var total fxp.Int
	gurps.Traverse(func(eqp *gurps.Equipment) bool {
		if eqp.ReallyEquipped() {
			for _, cat := range eqp.Tags {
				if strings.HasPrefix(strings.ToLower(cat), "ammotype:") {
					if uses == strings.ReplaceAll(cat[len("ammotype:"):], " ", "") {
						total += eqp.Quantity
						break
					}
				}
			}
		}
		return false
	}, false, false, ex.entity.CarriedEquipment...)
	return total
}

func (ex *legacyExporter) handleStyleIndentWarning(depth int, satisfied bool) {
	var style strings.Builder
	if depth > 0 {
		fmt.Fprintf(&style, "padding-left: %dpx;", depth*12)
	}
	if !satisfied {
		style.WriteString("color: red;")
	}
	if style.Len() != 0 {
		ex.out.WriteString(` style="`)
		ex.out.WriteString(style.String())
		ex.out.WriteString(`" `)
	}
}

func (ex *legacyExporter) handleSatisfied(satisfied bool) {
	if satisfied {
		ex.writeEncodedText("Y")
	} else {
		ex.writeEncodedText("N")
	}
}

func (ex *legacyExporter) handlePrefixDepth(key string, depth int) {
	if amt, err := strconv.Atoi(key[len("DEPTHx"):]); err != nil {
		ex.unidentifiedKey(key)
	} else {
		ex.writeEncodedText(strconv.Itoa(amt * depth))
	}
}

// writeParagraphs writes each line of the text as its own HTML paragraph, or nothing if the text is blank.
func (ex *legacyExporter) writeParagraphs(text string) {
	if strings.TrimSpace(text) != "" {
		for one := range strings.SplitSeq(text, "\n") {
			ex.out.WriteString("<p>")
			ex.writeEncodedText(one)
			ex.out.WriteString("</p>\n")
		}
	}
}

func (ex *legacyExporter) writeNote(note string) {
	if strings.TrimSpace(note) != "" {
		ex.out.WriteString(`<div class="note">`)
		ex.writeEncodedText(note)
		ex.out.WriteString("</div>")
	}
}

func (ex *legacyExporter) writeWithOptionalParens(key, text string) {
	if strings.TrimSpace(text) != "" {
		var pre, post string
		switch {
		case strings.HasSuffix(key, "_PAREN"):
			pre = " ("
			post = ")"
		case strings.HasSuffix(key, "_BRACKET"):
			pre = " ["
			post = "]"
		case strings.HasSuffix(key, "_CURLY"):
			pre = " {"
			post = "}"
		}
		ex.out.WriteString(pre)
		ex.writeEncodedText(text)
		ex.out.WriteString(post)
	}
}

// processBuffer runs the template scanner over buffer. Text is copied to the output until an '@' that is not followed
// by a digit starts a key; the key is the run of [A-Za-z0-9_] bytes that follows, and the byte that ends it is scanned
// again as text unless enhanced key parsing is on and it is a closing '@'. Each key is handed to f along with the
// buffer and the index scanning would resume from, and f returns the index to actually resume from, so that a loop
// handler can skip the body it consumed. A key that is still being accumulated when the buffer ends is returned as
// pending rather than dispatched: loop bodies drop it, while the top-level template emits it.
func (ex *legacyExporter) processBuffer(buffer []byte, f func(key string, buf []byte, index int) int) (pending string) {
	var keyBuffer bytes.Buffer
	lookForKeyMarker := true
	i := 0
	for i < len(buffer) {
		ch := buffer[i]
		i++
		switch {
		case lookForKeyMarker:
			var next byte
			if i < len(buffer) {
				next = buffer[i]
			}
			if ch == '@' && (next < '0' || next > '9') {
				lookForKeyMarker = false
			} else {
				ex.out.WriteByte(ch)
			}
		case ch == '_' || (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z'):
			keyBuffer.WriteByte(ch)
		default:
			if !ex.enhancedKeyParsing || ch != '@' {
				i--
			}
			i = f(keyBuffer.String(), buffer, i)
			keyBuffer.Reset()
			lookForKeyMarker = true
		}
	}
	return keyBuffer.String()
}

// subBufferExtractUpToMarker returns the text of buf between start and the next occurrence of marker, along with the
// index just past the marker (and past a closing '@' when enhanced key parsing is on). If the marker is absent, the
// rest of buf is returned and scanning ends.
func (ex *legacyExporter) subBufferExtractUpToMarker(marker string, buf []byte, start int) (buffer []byte, newStart int) {
	remaining := buf[start:]
	i := bytes.Index(remaining, []byte(marker))
	if i == -1 {
		return remaining, len(buf)
	}
	buffer = buf[start : start+i]
	start += i + len(marker)
	if ex.enhancedKeyParsing && start < len(buf) && buf[start] == '@' {
		start++
	}
	return buffer, start
}

func (ex *legacyExporter) handleColor(key string) {
	id := strings.ToLower(key[len("COLOR_"):])
	for _, c := range colors.Current() {
		if c.ID == id {
			ex.out.WriteString(c.Color.GetColor().String())
			return
		}
	}
	ex.unidentifiedKey(key)
}
