# Time input

**Source:** new (2026-12-03)  
**Mechanism:** (a) native `<input type="time">`  

## Purpose

A time of day in a form (an opening hour, a delivery slot's start). The browser supplies the entry and the 12 or 24 hour display of the user's locale; the submitted value is always 24-hour `HH:MM`, or `HH:MM:SS` when `step` asks for seconds.

## Structure

```html
<input type="time" class="h-9 w-full min-w-0 rounded-lg border border-input bg-card px-3 text-sm transition-colors outline-none placeholder:text-muted-foreground file:mr-3 file:h-full file:border-0 file:bg-transparent file:text-sm file:font-medium focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 aria-invalid:border-destructive aria-invalid:focus-visible:ring-destructive focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-50" id="start" name="start" value="09:30" min="08:00" max="17:00">
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<input type="time">` | the `input.md` classes | |

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/time-input`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `id` | string | - | |
| `name` | string | - | |
| `value` | string | - | `HH:MM` or `HH:MM:SS`, 24-hour; omitted when empty |
| `min` | string | - | the earliest time |
| `max` | string | - | the latest time |
| `step` | string | - | seconds between allowed values: `900` for quarter hours, `1` to show and submit seconds; absent = whole minutes |
| `required` | boolean | false | |
| `disabled` | boolean | false | |
| `invalid` | boolean | false | `aria-invalid="true"` |
| `describedBy` | string | - | `aria-describedby` |
| `class` | string | - | appended |
| `attrs` | attrs | - | on the `<input>` |

## Accessibility

A native time input. It needs an accessible name (a `<label for>`).

## Behaviour

**(a)** Native. The value has no date and no time zone: a time of day at a place. An instant (a moment on the clock everywhere) is a date and a time interpreted by the server in a zone the page names.

## Notes for a template author

As `date-input.md`: the values are escaped attribute values and are not checked; the server parses what is submitted.
