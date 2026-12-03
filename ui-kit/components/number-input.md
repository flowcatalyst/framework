# Number input

**Source:** new (2026-12-03). Supersedes the note in `input.md` that step buttons were not reproduced  
**Mechanism:** (a) native `<input type="number">`; (b) the two step buttons  

## Purpose

A number a person adjusts in small steps (a quantity, a count of copies, a rate): the native number input between a decrease and an increase button. For a number that is only typed (a price, an id), the plain `input.md` with `type="number"` is enough.

## Structure

```html
<div class="fc-number">
  <button type="button" class="fc-number-step" tabindex="-1" aria-label="Decrease" data-on:click="const i = el.parentElement.querySelector('input'); i.stepDown(); i.dispatchEvent(new Event('input', {bubbles: true})); i.dispatchEvent(new Event('change', {bubbles: true}))"><svg width="1em" height="1em" class="size-4" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-minus"/></svg></button>
  <input type="number" class="{the input.md classes} fc-number-input" id="qty" name="qty" value="3" min="1" max="99" step="1">
  <button type="button" class="fc-number-step" tabindex="-1" aria-label="Increase" data-on:click="const i = el.parentElement.querySelector('input'); i.stepUp(); i.dispatchEvent(new Event('input', {bubbles: true})); i.dispatchEvent(new Event('change', {bubbles: true}))"><svg width="1em" height="1em" class="size-4" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-plus"/></svg></button>
</div>
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<div class="fc-number">` | + `class` | one row |
| Decrease | `<button type="button" class="fc-number-step" tabindex="-1">` | `aria-label` = `Decrease` (catalog `kit.number.decrease`); icon `minus`; `disabled` with the input | calls the input's `stepDown()` |
| Input | `<input type="number">` | the `input.md` classes + `fc-number-input` (centred text, the browser's own spinner hidden) | the form field |
| Increase | `<button type="button" class="fc-number-step" tabindex="-1">` | `aria-label` = `Increase` (`kit.number.increase`); icon `plus` | calls `stepUp()` |

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/number-input`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `id` | string | - | required; validated |
| `name` | string | - | |
| `value` | string | - | plain decimal text; omitted when empty |
| `min` | string | - | |
| `max` | string | - | |
| `step` | string | - | absent = 1 (the browser's default); `0.5`, `0.01`; never `any` (the buttons cannot step it) |
| `placeholder` | string | - | |
| `required` | boolean | false | |
| `disabled` | boolean | false | on the input and both buttons |
| `invalid` | boolean | false | `aria-invalid="true"` on the input |
| `describedBy` | string | - | `aria-describedby` on the input |
| `class` | string | - | on the root |
| `attrs` | attrs | - | on the `<input>` (`inputmode="numeric"`, `data-bind:qty`) |

The numbers are strings so that what the server wrote is what the browser reads: `2.50` stays `2.50`, and no implementation formats a floating-point number.

## Accessibility

- The input is the native `spinbutton`: Arrow Up and Arrow Down step it, and it announces its value, minimum and maximum.
- The buttons are a pointer affordance for the same thing, so they are out of the Tab order (`tabindex="-1"`); they still have names for a screen reader's touch exploration.
- Needs an accessible name (a `<label for>`).

## Behaviour

**(a)** The input validates as any number input: the browser refuses a submit below `min`, above `max` or off the step.

**(b)** A button calls the input's own `stepDown()` or `stepUp()`, so the step, the bounds and the rounding are the browser's, then dispatches `input` and `change` from the input, as typing would: a `data-bind`, a dirty form or a live filter on the form sees the change.

Without Datastar the buttons do nothing and the field is a plain number input (the arrow keys still step it).

## Notes for a template author

- The values are escaped attribute values and are not checked. The server parses the submitted number and answers a field error for anything else.
- The number is shown as the browser's number input shows it, without grouping. To display a number in the user's locale use `local-number.md`.
