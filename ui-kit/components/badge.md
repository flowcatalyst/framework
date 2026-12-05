# Badge

**Source:** fc-web themed copy (`crates/fc-web/src/components/badge.rs`)  
**Mechanism:** (a) native  

## Purpose

A small label for a status or count. The `.fc-tag` hand-built equivalent is in `tag.md`.

A status is **soft**: a tint with a darker text of its hue (the `--fc-tag-*` tokens, as the utilities `bg-tag-*` and `text-tag-*-foreground`), drawn as a pill (`--fc-radius-tag`). The `*-solid` variants are the saturated fills with their `*-foreground` text: for a count, or for the one label on a page that must stand out.

## Structure

```html
<span class="inline-flex w-fit shrink-0 items-center justify-center gap-1 rounded-[var(--fc-radius-tag)] border px-2.5 py-0.5 text-xs font-semibold whitespace-nowrap border-transparent bg-tag-success text-tag-success-foreground">Active</span>
```

As a link: put the same class list on an `<a>`.

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<span>` | `BASE + variant [+ extra]` | Label text is the content |

## Options

Each row maps one option value to the classes (or attributes) it adds. Exactly one value per option applies; the first listed is the default unless stated.

### variant (default `primary`)

| Value | Classes added |
|---|---|
| primary | `border-transparent bg-tag-primary text-tag-primary-foreground` |
| secondary | `border-transparent bg-foreground/5 text-foreground` |
| outline | `border-border text-foreground` |
| destructive | `border-transparent bg-tag-danger text-tag-danger-foreground` |
| success | `border-transparent bg-tag-success text-tag-success-foreground` |
| info | `border-transparent bg-tag-info text-tag-info-foreground` |
| warn | `border-transparent bg-tag-warn text-tag-warn-foreground` |
| primary-solid | `border-transparent bg-primary text-primary-foreground` |
| destructive-solid | `border-transparent bg-destructive text-destructive-foreground` |
| success-solid | `border-transparent bg-success text-success-foreground` |
| info-solid | `border-transparent bg-info text-info-foreground` |
| warn-solid | `border-transparent bg-warning text-warning-foreground` |

### BASE (always)

| Classes |
|---|
| `inline-flex w-fit shrink-0 items-center justify-center gap-1 rounded-[var(--fc-radius-tag)] border px-2.5 py-0.5 text-xs font-semibold whitespace-nowrap` |

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/badge`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `variant` | enum(primary\|secondary\|outline\|destructive\|success\|info\|warn\|primary-solid\|destructive-solid\|success-solid\|info-solid\|warn-solid) | primary |  |
| `href` | string | - | renders `<a>` |
| `class` | string | - | e.g. `[&]:text-[11px]` |
| `attrs` | attrs | - |  |
| `default` | slot | - | label |

## Accessibility

Colour is never the only signal: the label text carries the status. A soft variant's text is the `--fc-tag-*-fg` token paired with its tint (5.7:1 or better with the default values, light and dark); a solid variant's is the `*-foreground` token paired with the fill.

## Behaviour

None.

## Notes for a template author

Parameters: variant, label, extra classes (the users list adds `[&]:text-[11px]` for role chips). Slot: content (text, or icon + text).
