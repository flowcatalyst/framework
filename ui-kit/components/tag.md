# Tag

**Source:** hand-built (`ui::tag, Severity`)  
**Mechanism:** (a) native  

## Purpose

A label with a severity: a tint with a darker text of its hue, as a pill. In fc-web's newer sections this role is played by `badge`; `tag` remains for the older hand-built sections.

## Structure

```html
<span class="fc-tag fc-tag-success">Active</span>
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<span>` | `.fc-tag` (12px, semibold, `--fc-radius-tag`, `padding .15rem .6rem`) + severity |  |

## Options

Each row maps one option value to the classes (or attributes) it adds. Exactly one value per option applies; the first listed is the default unless stated.

### severity

| Value | Class | Background | Text |
|---|---|---|---|
| success | fc-tag-success | `--fc-tag-success-bg` | `--fc-tag-success-fg` |
| info | fc-tag-info | `--fc-tag-info-bg` | `--fc-tag-info-fg` |
| warn | fc-tag-warn | `--fc-tag-warn-bg` | `--fc-tag-warn-fg` |
| danger | fc-tag-danger | `--fc-tag-danger-bg` | `--fc-tag-danger-fg` |
| secondary | fc-tag-secondary | `--fc-secondary-bg` | `--fc-secondary-fg` |
| primary | fc-tag-primary | `--fc-tag-primary-bg` | `--fc-tag-primary-fg` |

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/tag`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `severity` | enum(success\|info\|warn\|danger\|secondary\|primary) | secondary |  |
| `label` | string | - |  |

## Accessibility

Text carries the meaning (never colour alone).

## Behaviour

None.

## Notes for a template author

Parameters: label, severity. See `badge.md` for the Tailwind equivalent (`success|info|warn|destructive|secondary|primary|outline`, and the `*-solid` fills, which the tag does not have).
