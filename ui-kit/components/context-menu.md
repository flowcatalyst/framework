# Context menu

**Source:** new (2026-12-03); the menu and its items are those of `row-actions.md`  
**Mechanism:** (a) a native `popover`, links and buttons; (b) one Datastar expression opens the menu where the pointer is  

## Purpose

The actions for a thing, opened on that thing with the secondary mouse button, a long press, or the keyboard's context-menu key: a row of a table, a card, a file. It is a shortcut for people who look for it. **It is never the only way to reach an action**: every action in it is also reachable from something visible (the row's `row-actions.md`, a button on the card), because a context menu cannot be discovered and iOS Safari does not open one.

Two parts: the **menu**, and the **region** the user right-clicks.

## Structure

The region (the component, or the same attribute on any element):

```html
<div data-on:contextmenu__prevent="const m = document.getElementById('order-7-ctx'); const r = evt.target.getBoundingClientRect(); const x = evt.clientX || r.left; const y = evt.clientY || r.bottom; m.matches(':popover-open') || m.showPopover(); m.style.left = Math.max(8, Math.min(x, window.innerWidth - m.offsetWidth - 8)) + 'px'; m.style.top = Math.max(8, Math.min(y, window.innerHeight - m.offsetHeight - 8)) + 'px'; const f = m.querySelector('a, button'); f && f.focus()">
  … the content …
</div>
```

The menu:

```html
<div id="order-7-ctx" popover class="fc-row-menu" role="group" aria-label="Actions for order 7">
  <a href="/orders/7" class="fc-menu-item" data-on:click__capture="el.closest('[popover]').hidePopover()"><svg width="1em" height="1em" class="size-[1rem]" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-eye"/></svg><span>Open</span></a>
  <button type="button" class="fc-menu-item" aria-disabled="true" aria-label="Archive" aria-describedby="order-7-ctx-m2"><svg …#i-archive/><span>Archive<span id="order-7-ctx-m2" class="fc-menu-hint">Only a delivered order can be archived.</span></span></button>
  <div role="separator" class="fc-menu-separator"></div>
  <button type="button" class="fc-menu-item danger" data-on:click__capture="el.closest('[popover]').hidePopover()" data-on:click="document.getElementById('dlg-confirm').showModal()" aria-haspopup="dialog"><svg …#i-trash-2/><span>Cancel order…</span></button>
</div>
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Region | `<div data-on:contextmenu__prevent>` | `class` and `attrs` when given; no class of its own | what the user right-clicks; its content is the default slot |
| Menu | `<div id="{id}" popover class="fc-row-menu">` | `role="group"` and `aria-label` when `label` is given | in the top layer; closed until opened |
| Item, separator, disabled item | as `row-actions.md`, Parts | the disabled item's hint id is `{id}-m{i}`, `i` the item's index from 0 | |

## Props

Language-neutral parameters (see `_conventions.md`, Props).

**The menu.** Fixtures, from the ui-kit root: `fixtures/context-menu`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `id` | string | - | required; validated; the region names it |
| `label` | string | - | the menu's accessible name ("Actions for order 7") |
| `items` | list<action> | [] | the `action` of `row-actions.md`: `icon`, `label`, `href`, `attrs`, `destructive`, `disabledReason` |

**The region.** Fixtures: `fixtures/context-region`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `menu` | string | - | required; the menu's `id`, validated: it is written into the expression |
| `class` | string | - | on the `<div>` |
| `attrs` | attrs | - | on the `<div>` |
| `default` | slot | - | the content |

Where a `<div>` cannot go (a table row), put the attribute on the element itself: each implementation offers the expression as a helper that returns the one attribute for a menu id, to pass as `attrs` (a table row's, a card's).

## Rules

1. The items follow the rules of `row-actions.md`: destructive actions last, behind a separator, opening a confirmation; an action the user may not run on this record is shown disabled with its reason; an action the user may never run is left out.
2. One menu per record, with an id built from the record (`order-{id}-ctx`), as row actions have one menu per row. It can list the same actions as the row's menu.
3. Do not take the context menu away from text the user may want to copy or from links (the browser's own menu offers "open in a new tab" there): put the region on the row or the card, and keep it off long text.

## Accessibility

- Keyboard: the context-menu key and Shift+F10 fire the same event on the focused element, so the region must contain (or be) something focusable for a keyboard user to open the menu there. The menu then opens at that element, and focus moves to its first item.
- The menu is a disclosure of links and buttons, not an ARIA `menu` (as `row-actions.md`): Tab moves through the items, Escape and a click outside close it.
- Activating an item closes the menu first.
- iOS Safari fires no `contextmenu` event: see Purpose.

## Behaviour

**(a)** The popover's light dismiss and Escape are native. Links navigate.

**(b)** The region's expression (above) finds the menu, opens it unless it is open, places it at the pointer, kept 8px inside the viewport, and focuses the first item. An event from the keyboard has no pointer position (`clientX` and `clientY` are 0), so the menu is placed under the element the event came from. The browser's own context menu is prevented on the region only.

**(c)** The actions are the caller's `attrs`, as `row-actions.md`.

## Notes for a template author

- The menu's id enters the region's expression, so it is validated as an id. No data of the record enters an expression.
- Render the menu anywhere in the page (it is in the top layer when open); next to its region is the simplest.
