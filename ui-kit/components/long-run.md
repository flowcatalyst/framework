# Long run (progress of a long-running operation)

**Source:** new (2026-12-04; `docs/contracts/long-running-operations.md` section 18)  
**Mechanism:** (a) native; (c) a Datastar stream that the server patches while the run is active, and a Datastar post for the cancel  

## Purpose

Shows one long-running operation (a **run**: an export, an import, a bulk change) to the person waiting for it: its state, how far it is, why it failed, the link to its result, and a button that asks for it to stop. While the run is active the component opens a stream to the server, and the server patches the component with the run as it now is each time a push says the run changed. It never polls.

The component renders what it is given. Reading the run, the read rule, the cancel rule and the stream are the server's (Go `fwui.LongRuns`, Java `LongRunViews`; contract section 18): it maps the run's view (section 12.1) to these props.

## Structure

```html
<div class="fc-long-run" id="long-run-run_0HZXEQ5Y8JY5Z" data-state="running" role="group" aria-labelledby="long-run-run_0HZXEQ5Y8JY5Z-title" data-live-url="/ui/long-runs/run_0HZXEQ5Y8JY5Z/live" data-init="@get(el.dataset.liveUrl, {retry: 'always'})">
  <div class="fc-long-run-head"><span class="fc-long-run-title" id="long-run-run_0HZXEQ5Y8JY5Z-title">Orders export</span><span role="status"><span class="fc-tag fc-tag-info">Running</span></span></div>
  <progress class="h-2 w-full appearance-none overflow-hidden rounded-full bg-foreground/10 [&::-webkit-progress-bar]:bg-transparent [&::-webkit-progress-value]:rounded-full [&::-webkit-progress-value]:bg-primary [&::-webkit-progress-value]:transition-all [&::-moz-progress-bar]:rounded-full [&::-moz-progress-bar]:bg-primary" value="300" max="1000" aria-label="Orders export"></progress>
  <p class="fc-long-run-count">300 of 1000</p>
  <div class="fc-long-run-actions"><button class="inline-flex shrink-0 items-center justify-center border text-sm font-medium whitespace-nowrap transition-colors outline-none select-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-50 border-border text-foreground hover:bg-foreground/5 active:bg-foreground/10 h-8 gap-1.5 rounded-md px-3" type="button" data-action="/ui/long-runs/run_0HZXEQ5Y8JY5Z/cancel" data-on:click="@post(el.dataset.action, {retryMaxCount: 0})"><svg width="1em" height="1em" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-ban"/></svg>Cancel</button></div>
</div>
```

A run that succeeded, with a result to download:

```html
<div class="fc-long-run" id="long-run-run_0HZXEQ5Y8JY5Z" data-state="succeeded" role="group" aria-labelledby="long-run-run_0HZXEQ5Y8JY5Z-title">
  <div class="fc-long-run-head"><span class="fc-long-run-title" id="long-run-run_0HZXEQ5Y8JY5Z-title">Orders export</span><span role="status"><span class="fc-tag fc-tag-success">Finished</span></span></div>
  <p class="fc-long-run-count">1000 of 1000</p>
  <div class="fc-long-run-actions"><a href="/api/long-runs/run_0HZXEQ5Y8JY5Z/result" class="(button outline sm)"><svg ...#i-download/>orders.csv</a></div>
</div>
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<div class="fc-long-run">` | `id`; `data-state` = the state in lower case; `role="group"`, `aria-labelledby` = the title's id; + `class` | names the group by the title |
| Live hook | on the root, only while the state is `QUEUED` or `RUNNING` and `live` is given | `data-live-url` = `live`; `data-init="@get(el.dataset.liveUrl, {retry: 'always'})"` | (c) opens the stream; the URL never enters the expression |
| Head | `<div class="fc-long-run-head">` | the title, then the state | |
| Title | `<span class="fc-long-run-title">` | `id` = the root's id + `-title`; text `title`, else `kit.long_run.title` ("Background work") | |
| State | `<span role="status">` around a `tag` (`tag.md`) | the state's word from the catalog (`kit.long_run.state.{state}`); severity in the table below | a live region: a patched state is announced |
| Bar | `progress` (`progress.md`) | only while `QUEUED` or `RUNNING`; `aria-label` = the title's text; see "Bar and count" | |
| Count | `<p class="fc-long-run-count">` | see "Bar and count" | |
| Retry note | `<p class="fc-long-run-note">` | `RUNNING` with `retrying`: `kit.long_run.retrying` | |
| Stop note | `<p class="fc-long-run-note">` | `QUEUED` or `RUNNING` with `cancelRequested`: `kit.long_run.stopping` | |
| Error | `alert` (`alert.md`), variant `destructive`, icon `circle-x` | only `FAILED`: title `kit.long_run.failed`, description `errorMessage` when given | |
| Actions | `<div class="fc-long-run-actions">` | rendered only when it holds a button | |
| Result link | `button` (`button.md`) as a link: variant `outline`, size `sm`, icon `download`, `href` = `resultHref` | only `SUCCEEDED` with `resultHref`; label `resultName`, else `kit.long_run.download` | an ordinary link |
| Cancel button | `button`: variant `outline`, size `sm`, icon `ban`; `data-action` = `cancelAction`; `data-on:click="@post(el.dataset.action, {retryMaxCount: 0})"` | only `QUEUED` or `RUNNING`, with `cancelAction`, without `cancelRequested`; label `kit.long_run.cancel` | (c) |

## Options

### state

| Value | `data-state` | Tag severity | Bar |
|---|---|---|---|
| `QUEUED` | `queued` | `secondary` | indeterminate |
| `RUNNING` | `running` | `info` | see below |
| `SUCCEEDED` | `succeeded` | `success` | none |
| `FAILED` | `failed` | `danger` | none |
| `CANCELLED` | `cancelled` | `warn` | none |

An unknown state is refused (a programming error), as an unknown variant is.

### Bar and count

| `total` | `done` | Bar (`QUEUED`, `RUNNING`) | Count (every state) |
|---|---|---|---|
| above 0 | any | `value` = `done` (at most `total`), `max` = `total`; a `QUEUED` run's bar is indeterminate | `kit.long_run.count`: "{done} of {total}" |
| 0 (unknown) | above 0 | indeterminate (no `value`) | `kit.long_run.count_unknown`: "{done} done" |
| 0 | 0 | indeterminate | none |

Numbers are written as plain digits, without grouping, so both implementations render the same text in every language. A negative number is refused.

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/long-run`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `id` | string | - | required; the element id a patch replaces (`[A-Za-z][A-Za-z0-9_-]*`). The servers use `long-run-{run id}` |
| `title` | string | catalog `kit.long_run.title` | what the run is, for the reader ("Orders export"); the servers ask the application for it by the run's kind |
| `state` | enum(QUEUED\|RUNNING\|SUCCEEDED\|FAILED\|CANCELLED) | - | required; the view's `state` |
| `done` | integer | 0 | the view's `progress.done` |
| `total` | integer | 0 | the view's `progress.total`; 0 when the whole is unknown |
| `retrying` | boolean | false | a failed step waits to be tried again (the view carries `nextAttemptAt`) |
| `cancelRequested` | boolean | false | the view's `cancelRequested` |
| `errorMessage` | string | - | the view's `error.message`, shown for `FAILED` |
| `resultHref` | string | - | the view's `resultObject.href` (the result route); never a signed URL |
| `resultName` | string | - | the view's `resultObject.fileName` |
| `cancelAction` | string | - | the path the cancel button posts to; give it only when the viewer may cancel (the view's `canCancel`) |
| `live` | string | - | the path of the stream that patches the component |
| `class` | string | - | appended to the root's classes |

`cancelAction` and `live` are local paths (`/[A-Za-z0-9/_-]*`, not `//`): anything else is refused, as `path` is for `autocomplete.md`.

## Accessibility

- The root is a group named by the title. The state is text in a `role="status"` region, so a state that a patch changes is announced; the count and the bar are not live regions, so progress does not chatter.
- The bar is a native `progress` labelled by the title; an unknown total is an indeterminate bar, not a bar at 0.
- The failure is an `alert` without a role: the state's region already announces "Failed".
- The result link and the cancel button are ordinary controls in the Tab order. A patch morphs the root by id, so focus on the cancel button is kept until the button goes.

## Behaviour

- **(c) The stream.** While the run is active, `data-init` opens `GET live` with Datastar (`retry: 'always'`). The server renders the component on connect, then again each time a push on the run's topic arrives (coalesced), and patches it by id (mode `outer`, a morph: the live hook's attribute is unchanged, so the stream is not opened twice). When it has rendered a state that is final, the server ends the stream; Datastar reconnects (`retry: 'always'`) and the server answers `204`, which ends the retries. A stream the server ends at shut-down is opened again by the same rule, on another replica. Without a push module the server renders on a fallback interval instead (`fwui.Live`, `PushLive.stream`).
- **(c) Cancel.** The button posts to `cancelAction` (signals as JSON, never retried). The server asks for the run to be stopped and answers the component patched: the button goes and the stop note appears. The run itself becomes `CANCELLED` at its next step, and that change arrives on the stream. A refusal is a flash message (`flash-stack.md`).
- **(a) The result** is a link to the result route, which applies the read rule and answers the file (or a redirect to a signed URL made for that request).

## Notes for a template author

- Map the view, do not compute: the state, the counts, `cancelRequested`, the error message and the result link are the view's fields; `cancelAction` is given only when the view's `canCancel` is true.
- The title and the error message are text, escaped. The error message is the application's own text for the reader, or the framework's fixed one; it is never a stack trace.
- `resultHref`, `cancelAction` and `live` pass the URL checks; the two paths a Datastar action reads are attributes, never part of the expression.
- Not built: a list of runs, a time estimate, a component that starts a run (the application's own form does that and patches this component in).
