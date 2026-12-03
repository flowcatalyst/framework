# Tag input

**Source:** new (2026-12-03)  
**Mechanism:** (a) a text input and hidden inputs under one name; (b) adding and removing tags in the page  

## Purpose

A short list of free-text values in a form: labels on an order, e-mail domains, synonyms. The user types a value and presses Enter or a comma; each value becomes a tag that can be removed. To choose from a known set use `multi-select.md` or `pick-list.md`: a tag input does not check what is typed.

## Structure

```html
<div id="labels" class="fc-tags" data-max="5" data-on:click="…" data-on:keydown="…" data-on:change="…">
  <ul id="labels-list" class="fc-tags-list">
    <li class="fc-tags-item"><span>urgent</span><input type="hidden" name="labels" value="urgent"><button type="button" class="fc-tags-remove" aria-label="Remove urgent"><svg width="1em" height="1em" class="size-3" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-x"/></svg></button></li>
  </ul>
  <input type="text" id="labels-entry" class="fc-tags-entry" name="labels" placeholder="Add a label" autocomplete="off" maxlength="24">
  <ul hidden class="fc-tags-proto"><li class="fc-tags-item"><span></span><input type="hidden" name="labels" disabled><button type="button" class="fc-tags-remove"><svg width="1em" height="1em" class="size-3" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-x"/></svg></button></li></ul>
</div>
```

The three expressions are under Behaviour; the fixtures hold them whole.

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<div id="{id}" class="fc-tags">` | `data-max` when `max` is set; the three handlers; + `class` | looks like one field; a click anywhere in it focuses the entry |
| List | `<ul id="{id}-list" class="fc-tags-list">` | | the tags, in order |
| Tag | `<li class="fc-tags-item">` | | `<span>` the text, a hidden input that posts it, the remove button |
| Value | `<input type="hidden" name="{name}" value>` | `disabled` when the control is disabled | what the form posts |
| Remove | `<button type="button" class="fc-tags-remove">` | `aria-label` = `Remove {value}` (catalog `kit.tags.remove`); icon `x`; `disabled` when the control is disabled | |
| Entry | `<input type="text" id="{id}-entry" class="fc-tags-entry" name="{name}" autocomplete="off">` | `placeholder`, `maxlength`, `disabled`, `aria-invalid`, `aria-describedby`, `attrs` | where the user types; it carries the same `name` |
| Prototype | `<ul hidden class="fc-tags-proto">` with one empty tag | its hidden input is `disabled`, its button has no label yet | cloned for each tag added in the page |

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/tag-input`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `id` | string | - | required; validated; the parts derive from it (`{id}-list`, `{id}-entry`) |
| `name` | string | - | required; the name every value posts under |
| `values` | list<string> | [] | the tags, in the order given |
| `placeholder` | string | - | the entry's placeholder |
| `max` | number | - | whole number; the most tags the page will add; absent = no limit |
| `maxLength` | number | - | whole number; the entry's `maxlength` |
| `disabled` | boolean | false | the entry, the hidden inputs and the remove buttons are disabled; nothing is posted |
| `invalid` | boolean | false | `aria-invalid="true"` on the entry; the root's border turns red |
| `describedBy` | string | - | `aria-describedby` on the entry |
| `class` | string | - | on the root |
| `attrs` | attrs | - | on the entry (`list` for a `<datalist>` of suggestions, `aria-label`) |

## What the form posts, and what the server does with it

Every tag posts its value under `name`, and so does the entry: text the user typed and did not turn into a tag is not lost. So the server reads **all** the values of `name` and, for each one: splits it on commas, trims white space from the parts (the characters with the Unicode `White_Space` property, so a no-break space is trimmed too), and drops empty parts and repeats (an exact match; the first one is kept). That one rule also makes the control work without script, where the user types `urgent, fragile` into the entry and submits.

Each implementation offers that rule as a function over the posted values (Go `kit.TagValues`, Java `Kit.tagValues`), so a handler does not write it again.

The server enforces `max`, the length of a tag and what a tag may contain. The page's limits are a convenience.

## Accessibility

- The tags are a list; each remove button is a real button named for its tag (`Remove urgent`).
- The entry is a plain text input. Name it with a `<label for="{id}-entry">` (the Field's `for`), or `aria-label` in `attrs`.
- Keys in the entry: Enter or a comma adds what is typed; Backspace in an empty entry removes the last tag. Enter in an empty entry is left alone, so it submits the form as it does in any text input.
- Removing a tag moves focus to the entry.

## Behaviour

**(b) Adding.** The root's `data-on:keydown` turns Enter (when the entry holds text) and a comma into a `change` event on the entry, and ignores keys pressed during text composition. The root's `data-on:change`, which therefore also runs when the entry loses focus with text in it, does the adding:

`const t = evt.target; if (t.matches('.fc-tags-entry')) { const list = el.querySelector('.fc-tags-list'); t.value.split(',').map(v => v.trim()).filter(Boolean).forEach(v => { if ([...list.querySelectorAll('input')].some(i => i.value === v) || (el.dataset.max && list.children.length >= Number(el.dataset.max))) { return } const item = el.querySelector('.fc-tags-proto > li').cloneNode(true); item.querySelector('span').textContent = v; const i = item.querySelector('input'); i.disabled = false; i.value = v; item.querySelector('button').setAttribute('aria-label', 'Remove ' + v); list.append(item) }); t.value = ''; el.dispatchEvent(new Event('input', {bubbles: true})) }`

A value already in the list is skipped (exact match), and so is one beyond `data-max`. The typed text reaches the page only through `textContent`, `value` and `setAttribute`: it is never part of an expression and never parsed as markup. `'Remove ' + v` is the catalog message `kit.tags.remove` with `v` in the place of `{label}`.

**(b) Keys.**

`const t = evt.target; if (!evt.isComposing && t.matches('.fc-tags-entry')) { if (evt.key === ',' || (evt.key === 'Enter' && t.value.trim())) { evt.preventDefault(); t.dispatchEvent(new Event('change', {bubbles: true})) } else if (evt.key === 'Backspace' && !t.value) { const last = el.querySelector('.fc-tags-list > :last-child'); if (last) { last.remove(); el.dispatchEvent(new Event('input', {bubbles: true})) } } }`

**(b) Removing and focus.** One click handler on the root serves every remove button, including those of tags added in the page:

`const b = evt.target.closest('.fc-tags-remove'); if (b) { b.closest('.fc-tags-item').remove(); el.dispatchEvent(new Event('input', {bubbles: true})) }; el.querySelector('.fc-tags-entry').focus()`

Every change dispatches `input` from the root, so a dirty form (`dirty-form.md`) or a `data-on:input` on the form sees it.

**(a)** Without Datastar the tags the server rendered post as they are, and the entry posts what was typed; tags cannot be removed.

## Notes for a template author

- Values are user data: text and attribute values, escaped. Nothing of them enters an expression.
- The prototype's hidden input must stay `disabled`, or the form would post one empty value for it.
- Render the control again from the request on every answer: it keeps no state of its own beyond the DOM.
- Not built: suggestions of the kit's own (use a `<datalist>` through `attrs`), editing a tag in place, reordering.
