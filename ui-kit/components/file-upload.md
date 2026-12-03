# File upload

**Source:** new (2026-12-03)  
**Mechanism:** (a) native `<input type="file">` in a form; (b) dropping a file anywhere on the zone, and an early size check  

## Purpose

Choose one or more files to send with a form: a drop zone around the browser's own file input. The files travel in the form's `multipart/form-data` post, to a form route of the application.

## Structure

```html
<div class="fc-upload" data-on:dragover__prevent="el.classList.add('fc-upload-over')" data-on:dragleave="el.contains(evt.relatedTarget) || el.classList.remove('fc-upload-over')" data-on:drop__prevent="…">
  <svg width="1em" height="1em" class="fc-upload-icon" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-upload"/></svg>
  <p class="fc-upload-title">Drop a file here, or choose one</p>
  <p id="doc-hint" class="fc-upload-hint">PDF, up to 10 MB</p>
  <input type="file" id="doc" name="doc" class="fc-upload-input" accept=".pdf,application/pdf" required aria-describedby="doc-hint" data-max-bytes="10485760" data-too-large="A chosen file is larger than the limit." data-on:change="…">
</div>
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<div class="fc-upload">` | the three drag handlers; + `class` | the drop zone; `fc-upload-over` while a file is dragged over it |
| Icon | `<svg class="fc-upload-icon">` | icon `upload`, decorative | |
| Title | `<p class="fc-upload-title">` | `title`, else `Drop a file here, or choose one` (catalog `kit.upload.title`), or with `multiple` `Drop files here, or choose them` (`kit.upload.title_multiple`) | |
| Hint | `<p id="{id}-hint" class="fc-upload-hint">` | only with `hint` | what is accepted, in words |
| Input | `<input type="file" id="{id}" class="fc-upload-input">` | `name`, `accept`, `multiple`, `required`, `disabled`, `aria-invalid`, `aria-describedby` (`{id}-hint` then `describedBy`), with `maxBytes` the size check, `attrs` | the form field; it stays visible, so the browser shows the chosen file's name |

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/file-upload`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `id` | string | - | required; validated |
| `name` | string | - | |
| `title` | string | catalog | the zone's line of text |
| `hint` | string | - | "PDF, up to 10 MB": say the types and the limit here, the page does not work them out |
| `accept` | string | - | the input's `accept` (`.pdf,application/pdf`, `image/*`) |
| `multiple` | boolean | false | |
| `required` | boolean | false | |
| `disabled` | boolean | false | |
| `invalid` | boolean | false | `aria-invalid="true"`; the zone's border turns red |
| `describedBy` | string | - | id of the error text, after the hint in `aria-describedby` |
| `maxBytes` | number | - | whole number of bytes; adds the early size check |
| `class` | string | - | on the root |
| `attrs` | attrs | - | on the `<input>`; with `maxBytes` the control sets `data-on:change` itself, so do not pass that name |

## Accessibility

- The control is the native file input: it is focusable, Enter and Space open the file dialog, and the browser announces the chosen file. Name it with a `<label for>`.
- Dropping is an addition for pointer users, never the only way.
- The hint is the input's description; an error text is linked with `describedBy`.

## Behaviour

**(a)** The form must be `method="post"` with `enctype="multipart/form-data"`, and its route a form route. The files are in the request body, so the route's body limit bounds what can be sent.

**(b) Dropping.** `dragover` (prevented, so the zone accepts a drop) marks the zone, `dragleave` unmarks it when the pointer has left the zone, and `drop` gives the dropped files to the input and dispatches `change` from it:

`el.classList.remove('fc-upload-over'); const i = el.querySelector('.fc-upload-input'); const f = evt.dataTransfer.files; if (!i.disabled && f.length) { if (i.multiple) { i.files = f } else { const d = new DataTransfer(); d.items.add(f[0]); i.files = d.files }; i.dispatchEvent(new Event('change', {bubbles: true})) }`

A single-file input takes the first dropped file. `accept` is not applied to a drop (the browser applies it only in its dialog).

**(b) The size check.** With `maxBytes` the input carries the limit and the message as data attributes and checks on `change`:

`const big = [...el.files].some(f => f.size > Number(el.dataset.maxBytes)); el.setCustomValidity(big ? el.dataset.tooLarge : ''); big && el.reportValidity()`

The form then cannot be submitted with a file that is too large, and the user learns it before the upload, not after. The message is the catalog's `kit.upload.too_large`.

## Rules for the server

- **Everything the page checks is checked again.** `accept` and `maxBytes` are conveniences; the handler checks the size, the count and the type of what arrives, and treats the content type as the uploader's claim. Uploaded bytes are untrusted: validate them before they are served to another user.
- Set the route's body limit to what the form may send; a request above it is refused before the handler runs.
- **Large files are not built.** The page policy allows a form and a fetch to go only to the application itself (`form-action 'self'`, `connect-src 'self'`), so a server-rendered page cannot send a file straight to an object store with a signed URL. A file larger than the application should take through a form needs the SPA, or a ruling that widens the policy.

## Notes for a template author

- `title`, `hint` and `accept` are text and attribute values, escaped.
- The component writes no preview and no file list of its own: the native input shows what was chosen.
- Not built: upload progress, direct upload to an object store, image previews.
