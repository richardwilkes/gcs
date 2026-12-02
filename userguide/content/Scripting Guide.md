# Scripting Guide

> Available in GCS v5.36.0 and later.

Some fields, such as notes, support using JavaScript to resolve their content. Versions of GCS prior to v5.36.0 used a
simple expression evaluator instead. Expressions from those old data files are automatically transformed into the
equivalent JavaScript.

## Where scripts can be used

Fields that are scriptable have a Scripting Guide ![scripting guide](images/icons/scriptingGuide.svg) button next
to them to bring up this documentation. They come in two kinds:

- Fields that resolve to a **number**, such as an attribute's base value, a pool threshold, a trait's maximum level,
  an equipment value or weight, or an attack's damage, may contain either a number or a script. The whole field is run
  as a script when it isn't a plain number, so no tags are needed: `Math.floor($st / 2)`.
- Fields that resolve to **text**, such as notes, must have the scripting portion(s) wrapped in tags, like this:

```
My ST + DX is <script>$st + $dx</script> and my name is <script>entity.name</script>.
```

The script's value is the value of its last expression, or whatever a top-level `return` statement returns. A script
that uses `return` outside any function is treated as a function body, so its result is `undefined` if it reaches the
end without returning.

A [prerequisite](Prerequisites) can also be a script. There, the script's last value decides: `true` or empty text
means the requirement is met, `false` means it isn't, and any other text means it isn't, with that text shown as the
reason.

**Show line numbers in script fields** ![line numbers](images/icons/lineNumbers.svg), in the toolbar of an editor that
holds a script field, numbers the lines of its scripts, so you can find the line an error names. It turns line numbers
on or off in every script field at once, and the choice is kept. [General Settings](General%20Settings) has the same
switch.

## Globals

When your JavaScript code is called, the following globals are available for you to use:

- [console](Scripting/Console)
- [dice](Scripting/Dice)
- [entity](Scripting/Entity): The character sheet. Always defined, but check its `exists` property before using the
  rest, since a script in a library or template has no character to read.
- [Math](Scripting/Math%20Extensions) extensions
- [measure](Scripting/Measure)
- `self`: The object that the script is attached to. It isn't defined at all for scripts that have no owner, such as
  the height, weight, and age scripts of an ancestry, so test for it with `typeof self !== "undefined"`. Possible
  types:
  - [Attribute](Scripting/Attribute), for an attribute's base value and its pool thresholds
  - [Equipment](Scripting/Equipment)
  - [Equipment Modifier](Scripting/Equipment%20Modifier)
  - [Note](Scripting/Note)
  - [Skill](Scripting/Skill)
  - [Spell](Scripting/Spell)
  - [Trait](Scripting/Trait)
  - [Trait Modifier](Scripting/Trait%20Modifier)
  - [Weapon](Scripting/Weapon), for an attack's usage notes and damage
- [Top-Level Functions](Scripting/Top-Level%20Functions)
  - formatNum
  - iff
  - signedValue

In addition, when the script runs for a character sheet, any attributes you've defined for the sheet are available as
globals using their ID prefixed with a dollar sign, e.g. `$st` refers to the Strength attribute. Used as a number,
`$st` gives the attribute's value without the adjustments of the pools' current thresholds (a pool's maximum, or the
value a pool that counts up starts from), which is what point costs and attributes such as HP are calculated from,
while `$st.current` gives the value with them (a pool's current points). See [Attribute](Scripting/Attribute).

## Rules and limits

- Scripts run in strict mode. Variables you declare stay local to the script, and the globals above can't be replaced.
- Disabled items, and equipment with a quantity of 0, are invisible to scripts: they are left out of the lists and
  searches the [entity](Scripting/Entity) provides.
- A script that runs longer than the **Script Execution Limit** in [General Settings](General%20Settings) (0.05
  seconds by default) is stopped, and the field reports that the script timed out.
- A script whose value depends on itself, directly or through other fields, is stopped after 20 levels and reports a
  possible circular reference.
- When a script fails, a text field, such as notes, shows the error in place of the script's result, and a number,
  weight, or damage field uses 0, or no dice, instead. GCS marks the field either way, as it does a number, weight, or
  damage field whose script returns something that isn't a number, weight, or dice. See [Finding script
  errors](#finding-script-errors).
- The line in an error's position, the 3 in `3:5`, is the field's own line, as numbered beside the field when line
  numbers are turned on.

## Finding script errors

GCS marks a script that fails with a warning ![warning](images/icons/exclamationTriangle.svg):

- **In an editor**, the warning appears before the label of the field that holds the script. Hover over the label to
  read the error. The mark updates a moment after you stop typing. An attack's damage modifier fields have no label,
  so their warning stands alone where a label would be. A script [prerequisite](Prerequisites) shows its errors in the
  result beneath the script instead.
- **In a list**, a row whose item, or one of its enabled modifiers, has a failing script carries a **Script error(s)**
  tag. Hover over the tag to see each field and its error. In the Melee Attacks and Ranged Attacks lists, an attack is
  tagged for its notes and its damage, including damage dice set by a **Sets the value of** [feature](Features).
- **On a character sheet**, an attribute or point pool whose base value, threshold, or threshold explanation fails
  shows the warning after its name. Hover over the name or its value to read the error.

On a character sheet, and in the editors opened from it, scripts are run against the character, so the mark reports
whatever stops them: a thrown error, the time limit, or a circular reference. Where there is no character, such as in a
library, a template, **Default Attributes**, or an ancestry, there is nothing to check a script against, so only syntax
errors are marked. Add the item to a character sheet to catch errors that show up only when its script runs.

When a field uses [substitutions](Substitutions), its scripts run with each placeholder replaced by its value, so the
column of an error that follows a placeholder on the same line may be off.
