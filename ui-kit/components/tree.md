# Tree

**Source:** new (2026-12-03)  
**Mechanism:** (a) nested lists and native `<details>`; (c) optionally, a branch whose children the server sends when it is first opened  

## Purpose

A hierarchy the user browses and navigates: locations within regions, categories, folders of documents. Branches open and close; an item is a link to its page. It is navigation, not a form control: for choosing items use `multi-select.md` or `pick-list.md`.

## Structure

```html
<ul class="fc-tree" aria-label="Locations">
  <li><details class="fc-tree-branch" open>
    <summary class="fc-tree-row"><svg width="1em" height="1em" class="fc-tree-chevron" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-chevron-right"/></svg><span class="fc-tree-label">Western Cape</span></summary>
    <ul class="fc-tree-group">
      <li><a class="fc-tree-row fc-tree-leaf" href="/sites/epping" aria-current="page"><span class="fc-tree-label">Epping depot</span></a></li>
      <li><span class="fc-tree-row fc-tree-leaf"><span class="fc-tree-label">Unassigned</span></span></li>
    </ul>
  </details></li>
</ul>
```

A branch that has a page of its own, with icons:

```html
<li><details class="fc-tree-branch" open>
  <summary class="fc-tree-row"><svg … class="fc-tree-chevron" …#i-chevron-right/><svg width="1em" height="1em" class="fc-tree-icon" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-folder"/></svg><a class="fc-tree-label" href="/docs/contracts">Contracts</a></summary>
  <ul class="fc-tree-group">…</ul>
</details></li>
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<ul class="fc-tree">` | `id`, `aria-label` = `label`; + `class` | |
| Item | `<li>` | | one node |
| Branch | `<details class="fc-tree-branch">` | `open` when the node's `open` is set or a node below it is current; the node's `attrs` | a node with children, or with `branch` |
| Branch row | `<summary class="fc-tree-row">` | the chevron (`chevron-right`, turned when open), the node's icon, the label | toggles the branch |
| Branch label | `<a class="fc-tree-label" href>` with `href`, else `<span class="fc-tree-label">` | `aria-current="page"` when `current` | a click on the link navigates and does not toggle |
| Group | `<ul class="fc-tree-group">` | `id` = the node's `id`, when it has one | the children, indented, with a guide line; always present in a branch, also when it has no children yet |
| Leaf | `<a class="fc-tree-row fc-tree-leaf" href>` with `href`, else `<span class="fc-tree-row fc-tree-leaf">` | `aria-current="page"` when `current`; the node's `attrs` | a node without children |
| Icon | `<svg class="fc-tree-icon">` | the node's `icon`, decorative | optional, before the label |

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/tree`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `id` | string | - | optional; validated when given |
| `label` | string | - | the root's `aria-label` |
| `nodes` | list<node> | [] | the top level, in the order given |
| `class` | string | - | on the root |

**node:** `label` (string), `href` (string, optional), `icon` (Lucide name, optional), `current` (boolean: this node is the page being shown), `open` (boolean: the branch starts open), `children` (list<node>), `branch` (boolean: render a branch although `children` is empty, for children loaded later), `id` (string, optional, validated: the id of the branch's group, a patch target), `attrs` (attrs: on the `<details>` of a branch, on the row of a leaf).

A branch is open when its `open` is true **or** any node below it has `current`: the page the user is on is always visible. The caller does not compute that.

## Accessibility

- Nested lists of disclosures, not an ARIA `tree`: a branch is a native `<details>` (Enter and Space toggle it, the browser announces expanded and collapsed), the items are ordinary links, and Tab moves through what is visible. `role="tree"` is deliberately absent, because it promises arrow-key navigation the kit does not add.
- The current page's node has `aria-current="page"`.
- Icons and the chevron are decorative.

## Behaviour

**(a)** Opening and closing are the browser's. The open state lives in the page: after a navigation the server renders the tree again, and the branch of the current page is open.

**(c) Children loaded when a branch opens.** Give the node `branch: true`, an `id`, and the request in `attrs`:

`{"data-on:toggle__once": "el.open && @get('/ui/categories/7/children')"}`

The server answers with a patch that fills the group, by the node's `id`, in mode `inner`, with the `<li>` items of the level (the same markup, rendered by the same component code). `__once` makes the request once; a branch that is closed and opened again keeps what it has.

## Notes for a template author

- Labels are text and `href` passes the URL check; nothing of a node enters an expression (the lazy request above is the caller's own expression, with a path the caller writes).
- Rendering is recursive; the kit sets no depth limit, so the caller bounds what it loads.
- Not built: checkboxes on nodes, drag and drop, arrow-key navigation, remembering which branches the user opened.
