# Timeline

**Source:** new (2026-12-03)  
**Mechanism:** (a) native (an ordered list); the times are `local-time.md`  

## Purpose

What happened to one record, in order: an order's history, the stages of a delivery, the changes to a document. Each entry has a title, and optionally a time, who or what did it, a sentence of detail and further content. For rows to scan, sort and filter, use a table.

## Structure

```html
<ol class="fc-timeline" aria-label="Order history">
  <li class="fc-timeline-item" data-tone="success">
    <span class="fc-timeline-marker" aria-hidden="true"><svg width="1em" height="1em" class="size-4" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-check"/></svg></span>
    <div class="fc-timeline-content">
      <p class="fc-timeline-title">Delivered</p>
      <p class="fc-timeline-meta"><time datetime="2026-12-03T09:15:00Z" data-init="…"><span data-ignore-morph>2026-12-03 09:15:00 UTC</span></time> · Thabo N.</p>
      <p class="fc-timeline-description">Signed for at reception.</p>
      <div class="fc-timeline-body">… the entry's slot …</div>
    </div>
  </li>
  <li class="fc-timeline-item">
    <span class="fc-timeline-marker" aria-hidden="true"></span>
    <div class="fc-timeline-content"><p class="fc-timeline-title">Order placed</p></div>
  </li>
</ol>
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<ol class="fc-timeline">` | `aria-label` = `label`; + `class` | an ordered list, in the order given |
| Entry | `<li class="fc-timeline-item">` | `data-tone` for a tone other than the default | a line joins each marker to the next |
| Marker | `<span class="fc-timeline-marker" aria-hidden="true">` | the entry's icon, or empty (a plain dot) | decorative |
| Content | `<div class="fc-timeline-content">` | | |
| Title | `<p class="fc-timeline-title">` | | what happened |
| Meta | `<p class="fc-timeline-meta">` | the time (`local-time.md`'s `<time>`), then ` · `, then `meta`; one of them alone without the separator; left out when the entry has neither | when, and who |
| Description | `<p class="fc-timeline-description">` | only with `description` | |
| Body | `<div class="fc-timeline-body">` | only when the entry has a `value` and the caller filled the slot of that name | caller markup: a link, a diff, a badge |

## Options

### tone

| Value | Marker |
|---|---|
| `default` (or absent) | neutral; no `data-tone` attribute |
| `success` | green |
| `info` | blue |
| `warn` | orange |
| `danger` | red |

An unknown tone is refused. The tone colours the marker only: the title says what happened, so nothing is told by colour alone.

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/timeline`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `label` | string | - | the list's `aria-label` |
| `items` | list<entry> | [] | rendered in the order given: the caller decides newest first or oldest first |
| `class` | string | - | on the root |
| slots | slot per entry | - | named by the entry's `value` |

**entry:** `value` (string, optional: the name of the entry's slot), `title` (string), `at` (instant, RFC 3339, optional), `dateOnly` (boolean: show the date without the time), `meta` (string, optional: who or what), `description` (string, optional), `icon` (Lucide name, optional), `tone` (enum(default|success|info|warn|danger)).

## Accessibility

An ordered list named by `label`. Markers and the joining line are decorative. A time is a `<time>` element with the instant in `datetime`, shown in the viewer's locale and time zone (`local-time.md`).

## Behaviour

**(a)** Native. To add an entry to a live page, the server patches the list (give it an `id` through the page's own wrapper, or re-render the region that holds it).

## Notes for a template author

- Titles, meta and descriptions are text, escaped. The body is the caller's markup, as any slot.
- Long histories are paged by the page, not by the component: render what the user asked for and link to the rest (`cursor-pager.md`).
- Not built: grouping by day, a collapsed "show more" in the middle, a horizontal form.
