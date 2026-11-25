# Search select

**Source:** new (Go platform port; the platform's `SearchSelect`; replaces PrimeVue `Select` with `filter` where the choice is a navigation)  
**Mechanism:** (a) native `<details>` + links (works without Datastar); (b) option search; (c) the choice fetched live; (d) form mode: native radios that post the value  

## Purpose

Choose **one** value from a list that is long enough to need a search box, where choosing is a navigation: a closed control that shows the chosen option (or a placeholder) and opens into a searchable list of links. Each option is an ordinary link built from its value (`?app=orders`), so the control works as plain links without script, and in a live page the same link is fetched instead of followed. In link mode nothing is submitted: there is no input to hold the value. With `name` set the control is a **form field** (form mode): the options are radios of that name, so a GET or POST form sends the chosen value (`?app=orders`) and a filter can auto-submit on change. `select.md` stays the choice for a short list; `multi-select.md` for several values.

## Structure

Chosen option, plain links:

```html
<div id="app-field" class="fc-form-field">
<span id="app-label" class="fc-field-label">Application</span>
<details class="fc-multiselect" data-on:toggle="el.open &amp;&amp; el.querySelector(&#39;.fc-multiselect-search&#39;).focus()">
<summary class="fc-select fc-multiselect-trigger" aria-labelledby="app-label app-summary"><span id="app-summary" class="fc-multiselect-summary">Beta</span></summary>
<div class="fc-multiselect-panel" data-signals:app-search="&#39;&#39;">
<input type="search" class="fc-input fc-multiselect-search" placeholder="Search" aria-label="Search Application" autocomplete="off" data-bind:app-search>
<div id="app-options" class="fc-multiselect-options" role="listbox" aria-labelledby="app-label">
<a class="fc-multiselect-option" role="option" href="/x?app=a" aria-selected="false" data-filter-text="alpha a" data-show="!$appSearch.trim() || el.dataset.filterText.includes($appSearch.trim().toLowerCase())" data-on:click="const d = el.closest(&#39;details&#39;); d.querySelector(&#39;.fc-multiselect-summary&#39;).textContent = el.textContent; d.querySelectorAll(&#39;[role=option]&#39;).forEach(o =&gt; o.setAttribute(&#39;aria-selected&#39;, o === el)); d.open = false">Alpha</a>
<a class="fc-multiselect-option" role="option" href="/x?app=b" aria-selected="true" data-filter-text="beta b" data-show="!$appSearch.trim() || el.dataset.filterText.includes($appSearch.trim().toLowerCase())" data-on:click="const d = el.closest(&#39;details&#39;); d.querySelector(&#39;.fc-multiselect-summary&#39;).textContent = el.textContent; d.querySelectorAll(&#39;[role=option]&#39;).forEach(o =&gt; o.setAttribute(&#39;aria-selected&#39;, o === el)); d.open = false">Beta</a>
<p class="fc-multiselect-empty" style="display: none" data-show="$appSearch.trim() &amp;&amp; ![...el.parentElement.querySelectorAll(&#39;[data-filter-text]&#39;)].some(o =&gt; o.dataset.filterText.includes($appSearch.trim().toLowerCase()))">No matches</p>
</div>
</div>
</details>
</div>
```

Form mode (`name` set), optional field with a placeholder, `optionAttrs` auto-submitting a filter form (expressions shortened here; the fixtures hold them whole):

```html
<div id="app-field" class="fc-form-field">
<span id="app-label" class="fc-field-label">Application</span>
<details class="fc-multiselect" data-placeholder="All Applications" data-on:change="if (evt.target.matches(&#39;input[type=radio]&#39;)) { ... }" data-on:toggle="el.open &amp;&amp; ...focus()">
<summary class="fc-select fc-multiselect-trigger" aria-labelledby="app-label app-summary"><span id="app-summary" class="fc-multiselect-summary">Beta</span></summary>
<div class="fc-multiselect-panel" data-signals:app-search="&#39;&#39;">
<input type="search" class="fc-input fc-multiselect-search" placeholder="Search" aria-label="Search Application" autocomplete="off" data-bind:app-search>
<div id="app-options" class="fc-multiselect-options" role="radiogroup" aria-labelledby="app-label">
<label class="fc-multiselect-option"><input type="radio" class="fc-multiselect-radio" name="app" value="" data-on:change="el.form.requestSubmit()"><span>All Applications</span></label>
<label class="fc-multiselect-option" data-filter-text="alpha a" data-show="..."><input type="radio" class="fc-multiselect-radio" name="app" value="a" data-on:change="el.form.requestSubmit()"><span>Alpha</span></label>
<label class="fc-multiselect-option" data-filter-text="beta b" data-show="..."><input type="radio" class="fc-multiselect-radio" name="app" value="b" checked data-on:change="el.form.requestSubmit()"><span>Beta</span></label>
<p class="fc-multiselect-empty" style="display: none" data-show="...">No matches</p>
</div>
</div>
</details>
</div>
```

Embedded (inside a Field; the Field draws the visible label, description and error):

```html
<span id="app-label" class="fc-sr-only">Application</span>
<details class="fc-multiselect max-w-xs" data-on:toggle="...">
<summary class="fc-select fc-multiselect-trigger" aria-labelledby="app-label app-summary">...</summary>
...
</details>
```

The Field's visible label is the visual label; the hidden span is the accessible name, because a `<label for>` cannot name a `<summary>`. The control no longer draws `{id}-field`, so the Field may use that id.

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<div id="{id}-field" class="fc-form-field">` | as `multi-select.md` | |
| Label | `<span id="{id}-label" class="fc-field-label">` | | names the trigger (with the summary) and the option list |
| Disclosure | `<details class="fc-multiselect" data-on:toggle>` | closed; form mode adds `data-placeholder`, `data-on:change`, and the class `fc-multiselect-disabled` when `disabled` | native open/close (a); `data-on:toggle` focuses the search box on open (both modes) |
| Trigger | `<summary class="fc-select fc-multiselect-trigger" aria-labelledby="{id}-label {id}-summary">` | the select's chevron look; form mode adds `aria-disabled="true"` and `tabindex="-1"` (`disabled`), `aria-invalid="true"` (`invalid`), `aria-describedby` (`describedBy`) | |
| Summary | `<span id="{id}-summary" class="fc-multiselect-summary">` | ellipsis | the chosen option's label, else `placeholder`, else empty; a live choice (or, in form mode, any change) rewrites its text in the browser |
| Panel | `<div class="fc-multiselect-panel" data-signals:{kebab-signal}="''">` | inline below the trigger | declares the search signal |
| Search | `<input type="search" class="fc-input fc-multiselect-search" placeholder="Search" aria-label="Search {label}" autocomplete="off" data-bind:{kebab-signal}>` | no `name`: never submitted | always present |
| Options | `<div id="{id}-options" class="fc-multiselect-options" role="listbox" aria-labelledby="{id}-label">` | max-height 14rem, scrolls; form mode: `role="radiogroup"` | |
| Option | `<a class="fc-multiselect-option" role="option" href aria-selected="true\|false" data-filter-text data-show data-on:click>` + the label as text | | one per option, in the order given |
| Option (form mode) | `<label class="fc-multiselect-option" data-filter-text data-show><input type="radio" class="fc-multiselect-radio" name="{name}" value [checked] [required] [disabled] {optionAttrs}><span>label</span></label>` | the radio is visually hidden but focusable; the label is the highlighted row | one per option; no role / `aria-selected` (native radio semantics) |
| None-radio (form mode) | `<label class="fc-multiselect-option"><input type="radio" class="fc-multiselect-radio" name="{name}" value="">` + `<span>{placeholder}</span></label>` | no `data-filter-text` / `data-show`: always visible | first option when `placeholder` is set and `required` is false; checked when nothing (or an unknown value) is selected |
| Empty | `<p class="fc-multiselect-empty">` | | shown instead of the options when there are none (`emptyText`) |
| No matches | `<p class="fc-multiselect-empty" style="display: none" data-show>` | last in the options, only when there is at least one option | shown while the search text is non-empty and no option's `data-filter-text` includes it (lower-cased); text `No matches` (catalog `kit.search_select.no_matches`) |

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/search-select`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `id` | string | - | required; validated (`[A-Za-z][A-Za-z0-9_-]*`); the parts derive from it (`{id}-field`, `{id}-label`, `{id}-summary`, `{id}-options`) |
| `label` | string | - | |
| `options` | list<{value, label}> | [] | shown in the order given: the caller sorts them |
| `selected` | string | - | the chosen value; one that is not among the options is the same as none |
| `name` | string | - | selects **form mode**: the options are radios of this name and post their value; empty = link mode |
| `href` | function(value) -> URL | - | required in link mode, unused in form mode; the address an option links to, from its value. It passes the URL check (`server-rendered-ui.md` section 3 rule 3) like any `href`. **In a fixture** it is a string where `{value}` stands for the option's value, substituted as is: the test adapter of each implementation builds the function from it |
| `placeholder` | string | - | the summary when nothing is chosen; in form mode also the none-radio's label (optional field only) |
| `signal` | string | - | required; the search text's signal (camelCase, unique per page) |
| `emptyText` | string | `No options` | |
| `optionAttrs` | attrs | - | link mode: on every option link (a live link: `{"data-on:click__prevent": "@get(el.href)"}`); form mode: on every radio, the none-radio too (a filter's auto-submit `{"data-on:change": "el.form.requestSubmit()"}`); see Behaviour |
| `required` | boolean | false | form mode only: `required` on every radio; there is no none-radio |
| `disabled` | boolean | false | form mode only: `disabled` on every radio, `aria-disabled="true"` and `tabindex="-1"` on the summary, class `fc-multiselect-disabled` on the `<details>` (CSS: no pointer events, muted) |
| `invalid` | boolean | false | form mode only: `aria-invalid="true"` on the summary |
| `describedBy` | string | - | form mode only: `aria-describedby` on the summary (help or error text) |
| `embedded` | boolean | false | inside `field.md`'s Field: no root `<div>` (so no `{id}-field`), the label span stays as `<span id="{id}-label" class="fc-sr-only">` (visually hidden), and `class` goes on the `<details>`; everything else is unchanged, in both modes |
| `class` | string | - | appended to the root's `fc-form-field` |

## Accessibility

- The trigger is a native `<summary>` (Enter/Space toggle it); its name is the label plus the current summary.
- The list is a `role="listbox"` named by the label, its links `role="option"` with `aria-selected`. The links are in the Tab order and activate with Enter; there is no arrow-key roving (as `multi-select.md`).
- The search box has an `aria-label`; filtering hides options with `display: none`, which removes them from the accessibility tree.
- Without Datastar every option is visible and each is a working link (form mode: every option is a working radio and the form posts the checked one).
- Form mode: the list is a `role="radiogroup"` named by the label; the options are native radios, so Tab enters the group at the checked radio (the first when none is checked) and the arrow keys move and choose, with no emulation. The radios are visually hidden, not `display: none`; the focused option shows a focus ring. The summary stays a native `<summary>`; `invalid` and `describedBy` are on it, and a disabled control is out of the Tab order.

## Behaviour

**(a)** `<details>` opens inline (no positioning code). Choosing is following the option's link.

**(b)** Search: the input binds `{signal}`; each option has `data-filter-text` and `data-show="!${signal}.trim() || el.dataset.filterText.includes(${signal}.trim().toLowerCase())"` (user text is a signal value and a data attribute, never code). `data-filter-text` is the label lower-cased, followed by a space and the value lower-cased **when the value differs from the label** (the rule of `multi-select.md`).

**(b)** Each option's click runs first the choice handler: it writes the option's text into the summary, sets `aria-selected` on the options (true on this one only) and closes the disclosure:

`const d = el.closest('details'); d.querySelector('.fc-multiselect-summary').textContent = el.textContent; d.querySelectorAll('[role=option]').forEach(o => o.setAttribute('aria-selected', o === el)); d.open = false`

That is `data-on:click` on every option. Without further attributes the browser then follows the link.

**(c)** A live page puts the fetch in `optionAttrs`. The attributes are added to every option, a name that is also set by the control replaces it, and one case is composed: with `data-on:click__prevent` in `optionAttrs` the option carries no `data-on:click`, and its `data-on:click__prevent` is the choice handler, `; ` and the given expression, so the link does not navigate and the page is patched instead (`fixtures/search-select/live`). The answer patches the summary by its id (`{id}-summary`) if it changes the choice (for example when the choice is rejected), and the options by `{id}-options`; it never re-renders the disclosure, so it stays as the choice handler left it and the search text is kept.

**(both modes)** The `<details>` carries `data-on:toggle="el.open && el.querySelector('.fc-multiselect-search').focus()"`: opening the list focuses the search box. The "no matches" message's `data-show` is `${signal}.trim() && ![...el.parentElement.querySelectorAll('[data-filter-text]')].some(o => o.dataset.filterText.includes(${signal}.trim().toLowerCase()))` (user text stays a signal value and a data attribute).

**(d) Form mode.** `name` set:

- `href` is not needed. `optionAttrs` go on each radio as given (nothing the control sets on a radio can collide, so there is no composition rule): a filter's `data-on:change="el.form.requestSubmit()"`, or a live filter's handler.
- Options use the same `data-filter-text` rule and `data-show` expression as link mode, on the `<label>`.
- The chosen option is the radio with `checked`; a `selected` that is not among the options checks no radio, or the none-radio when there is one. With `placeholder` and not `required` the first option is the none-radio (value `""`, label the placeholder), so a choice can always be cleared; with `required` the placeholder is only the summary text and the empty submission is refused by the browser.
- `<details>` carries `data-placeholder="{placeholder}"` and a `data-on:change` that, when the event target is a radio, sets the summary's text to the checked radio's label (its `nextElementSibling`'s text), or to `el.dataset.placeholder` when the checked radio's value is `""` or none is checked; then, if the target is not `:focus-visible` (a pointer choice, not the arrow keys), closes the disclosure (`el.open = false`). Keyboard users move through the group without the list closing. Changes from the search box are ignored by that handler.

  `if (evt.target.matches('input[type=radio]')) { const r = el.querySelector('.fc-multiselect-options input:checked'); el.querySelector('.fc-multiselect-summary').textContent = r && r.value ? r.nextElementSibling.textContent : el.dataset.placeholder; if (!evt.target.matches(':focus-visible')) el.open = false }`

- With `required`, `<details>` also carries `data-on:invalid__capture="el.open = true"`: the radios' `invalid` event (which does not bubble, hence the capture) opens the list when the browser refuses the empty submission, since it can only point at a control that is shown; otherwise the refusal is silent (Chrome: "An invalid form control is not focusable").
- The search box has no `name`: it is never submitted.

## Notes for a template author

- Values and labels are user data: they go into `href` (through the URL check), `data-filter-text` and text, all escaped; never into an expression. The caller builds `href` with its own query escaping.
- `placeholder` and `emptyText` are text.
- The control keeps no selection of its own: render it again from the request (`selected`) on every page (in form mode the radios hold the choice until then).
- Form mode values, names and labels are data too: `name` and `value` are attribute values, labels are text; none goes into an expression.
