# Stepper

**Source:** new (2026-12-03)  
**Mechanism:** (a) native (a list; completed steps may be links)  

## Purpose

Shows where the user is in a fixed sequence of steps (a checkout, an onboarding, an import in three stages): which are done, which is current, which are still to come. It shows progress; it does not hold the form. Each step is a page or a server-rendered state of the application, and the stepper is rendered again with it.

## Structure

```html
<ol class="fc-stepper" aria-label="Checkout">
  <li class="fc-step" data-state="complete"><a class="fc-step-body" href="/checkout/cart"><span class="fc-step-marker" aria-hidden="true"><svg width="1em" height="1em" class="size-4" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-check"/></svg></span><span class="fc-step-text"><span class="fc-step-title">Cart</span><span class="fc-step-description">3 items</span></span><span class="fc-sr-only">Completed</span></a></li>
  <li class="fc-step" data-state="current" aria-current="step"><span class="fc-step-body"><span class="fc-step-marker" aria-hidden="true">2</span><span class="fc-step-text"><span class="fc-step-title">Delivery</span></span></span></li>
  <li class="fc-step" data-state="upcoming"><span class="fc-step-body"><span class="fc-step-marker" aria-hidden="true">3</span><span class="fc-step-text"><span class="fc-step-title">Payment</span></span></span></li>
</ol>
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<ol class="fc-stepper">` | `fc-stepper-vertical` for `orientation: vertical`; `aria-label` = `label`; + `class` | an ordered list: the order is the meaning |
| Step | `<li class="fc-step" data-state="complete\|current\|upcoming">` | `aria-current="step"` on the current one | |
| Body | `<a class="fc-step-body" href>` for a completed step with `href`, else `<span class="fc-step-body">` | | |
| Marker | `<span class="fc-step-marker" aria-hidden="true">` | the icon `check` for a completed step, else the step's number (from 1) | decorative |
| Text | `<span class="fc-step-text">` | `<span class="fc-step-title">`, then `<span class="fc-step-description">` when there is one | |
| State text | `<span class="fc-sr-only">Completed</span>` | only on a completed step; catalog `kit.stepper.completed` | the state in words, for a screen reader |

## Options

### state

Decided by `current`, never given per step:

| Step | State |
|---|---|
| before the step whose `value` is `current` | `complete` |
| the step whose `value` is `current` | `current` |
| after it | `upcoming` |
| every step, when `complete` is true | `complete` |
| every step, when `current` is absent or names no step | `upcoming` |

### orientation

| Value | Effect |
|---|---|
| `horizontal` (default) | steps side by side, a rule above each |
| `vertical` | class `fc-stepper-vertical`: steps stacked, a line joining the markers |

An unknown orientation is refused.

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/stepper`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `label` | string | - | the list's `aria-label` ("Checkout") |
| `steps` | list<step> | [] | in order |
| `current` | string | - | the `value` of the current step |
| `complete` | boolean | false | every step is complete (the page after the last step) |
| `orientation` | enum(horizontal\|vertical) | horizontal | |
| `class` | string | - | on the root |

**step:** `value` (string, unique in the list), `title` (string), `description` (string, optional), `href` (string, optional: where a completed step links to; ignored for the current and upcoming steps, which are never links).

## Accessibility

- An ordered list named by `label`; the current step has `aria-current="step"`; a completed step says "Completed" in text, not by its colour or its check mark alone.
- A completed step with `href` is an ordinary link in the Tab order. Steps that are not links are not focusable.

## Behaviour

**(a)** Native. A step link is a navigation: the application decides whether going back is allowed and what it keeps, and leaves `href` out when it is not.

## Notes for a template author

- Decide `current` on the server from the state of the record, not from a request parameter alone: a URL that names step 4 does not make steps 1 to 3 complete.
- Titles and descriptions are text, escaped; `href` passes the URL check.
- Not built: a step marked as failed, steps that can be done in any order, a stepper that holds its panels (use `tab-list.md` for content the user moves between freely).
