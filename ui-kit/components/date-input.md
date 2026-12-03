# Date input

**Source:** new (2026-12-03)  
**Mechanism:** (a) native `<input type="date">`  

## Purpose

One calendar day in a form. The browser supplies the keyboard entry, the picker and the localised display; the submitted value is always `YYYY-MM-DD`. Use it for any date a person types or picks. For a range use `date-range.md`; for a month grid whose days carry state (deliveries per day, days that cannot be booked) use `calendar.md`.

## Structure

```html
<input type="date" class="h-9 w-full min-w-0 rounded-lg border border-input bg-card px-3 text-sm transition-colors outline-none placeholder:text-muted-foreground file:mr-3 file:h-full file:border-0 file:bg-transparent file:text-sm file:font-medium focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 aria-invalid:border-destructive aria-invalid:focus-visible:ring-destructive focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-50" id="due" name="due" value="2026-12-24" min="2026-12-01" max="2026-12-31">
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<input type="date">` | the `input.md` classes | |

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/date-input`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `id` | string | - | |
| `name` | string | - | |
| `value` | string | - | `YYYY-MM-DD`; omitted when empty |
| `min` | string | - | `YYYY-MM-DD`; the first day the picker offers |
| `max` | string | - | `YYYY-MM-DD`; the last day the picker offers |
| `required` | boolean | false | |
| `disabled` | boolean | false | |
| `invalid` | boolean | false | `aria-invalid="true"` |
| `describedBy` | string | - | `aria-describedby` (error or help id) |
| `class` | string | - | appended |
| `attrs` | attrs | - | on the `<input>` |

## Accessibility

A native date input: each browser's own keyboard entry and picker. It needs an accessible name (a `<label for>`, normally the Field's). Link the error text with `describedBy`.

## Behaviour

**(a)** Native. The browser refuses a submit outside `min` and `max`. The value is the day as text; which time zone's day it is belongs to the page, so say it in the label when it matters.

## Notes for a template author

- `value`, `min` and `max` are attribute values, escaped. They are not checked: a value the browser cannot read shows an empty control, which is what a form re-rendered from a bad request should show. The server parses the submitted value and answers a field error for anything that is not a date.
- There is no script and no popup of the kit's own: the picker is the browser's.
