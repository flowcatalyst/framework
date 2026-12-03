# Calendar

**Source:** new (2026-12-03)  
**Mechanism:** (a) a month grid of links, or of radios in form mode (works without Datastar); (c) optionally, the month changed by a patch  

## Purpose

One month as a grid, rendered by the server, for when the days themselves carry something: the day whose schedule the page shows, days with deliveries, days that cannot be booked. Choosing a day is following its link (link mode) or checking its radio (form mode, with `name`). To ask for a date in a form with nothing to show per day, use `date-input.md`: the browser's picker is better at that.

## Structure

Link mode (a week shown; the fixtures hold whole months):

```html
<div id="cal" class="fc-calendar" role="group" aria-labelledby="cal-caption">
  <div class="fc-calendar-header">
    <a class="fc-icon-btn" href="/schedule?month=2026-11" aria-label="Previous month"><svg width="1em" height="1em" class="size-4" aria-hidden="true"><use href="/icons/lucide-sprite.svg#i-chevron-left"/></svg></a>
    <span id="cal-caption" class="fc-calendar-caption" aria-live="polite">December 2026</span>
    <a class="fc-icon-btn" href="/schedule?month=2027-01" aria-label="Next month"><svg …#i-chevron-right/></a>
  </div>
  <table class="fc-calendar-grid">
    <thead><tr><th scope="col" abbr="Monday">Mo</th> … <th scope="col" abbr="Sunday">Su</th></tr></thead>
    <tbody>
      <tr>
        <td></td>
        <td><a class="fc-calendar-day" href="/schedule?day=2026-12-01"><span aria-hidden="true">1</span><span class="fc-sr-only">Tuesday 1 December 2026</span></a></td>
        <td><a class="fc-calendar-day" href="/schedule?day=2026-12-02"><span aria-hidden="true">2</span><span class="fc-sr-only">Wednesday 2 December 2026</span></a></td>
        <td><a class="fc-calendar-day fc-calendar-today" href="/schedule?day=2026-12-03"><span aria-hidden="true">3</span><span class="fc-sr-only">Thursday 3 December 2026, Today</span></a></td>
        …
      </tr>
    </tbody>
  </table>
</div>
```

The selected day, a marked day, and a day that cannot be chosen, in link mode:

```html
<a class="fc-calendar-day" href="…" aria-current="date"><span aria-hidden="true">12</span><span class="fc-sr-only">Saturday 12 December 2026</span></a>
<a class="fc-calendar-day" href="…"><span aria-hidden="true">12</span><span class="fc-sr-only">Thursday 12 February 2026, 3 deliveries</span><span class="fc-calendar-mark" aria-hidden="true"></span></a>
<span class="fc-calendar-day" aria-disabled="true"><span aria-hidden="true">14</span><span class="fc-sr-only">Saturday 14 February 2026, Not available</span></span>
```

A day in form mode:

```html
<label class="fc-calendar-day"><input type="radio" class="fc-calendar-radio" name="pickupDate" value="2028-02-29" checked required><span aria-hidden="true">29</span><span class="fc-sr-only">Tuesday 29 February 2028</span></label>
```

## Parts

| Part | Element | Classes / attributes | Role |
|---|---|---|---|
| Root | `<div id="{id}" class="fc-calendar" role="group" aria-labelledby="{id}-caption">` | + `class` | the patch target for a month change |
| Header | `<div class="fc-calendar-header">` | previous, caption, next | |
| Previous, next | `<a class="fc-icon-btn" href aria-label>` with the icon `chevron-left` / `chevron-right` and `navAttrs`; without an href `<button type="button" class="fc-icon-btn" aria-disabled="true" aria-label>` | labels `Previous month`, `Next month` (catalog `kit.calendar.previous`, `kit.calendar.next`) | a link to the same page for another month |
| Caption | `<span id="{id}-caption" class="fc-calendar-caption" aria-live="polite">` | `{month name} {year}` (catalog `kit.calendar.caption`) | names the group; announced when a patch changes the month |
| Grid | `<table class="fc-calendar-grid">` | | |
| Weekday | `<th scope="col" abbr="{long name}">{two letters}</th>` | seven, from `weekStart` | catalog `kit.calendar.weekday.*`, `kit.calendar.weekday_short.*` |
| Week | `<tr>` | only the weeks that hold a day of the month (four to six) | |
| Empty cell | `<td></td>` | before the 1st and after the last day | days of other months are not shown |
| Day, link mode | `<td><a class="fc-calendar-day" href>` | `fc-calendar-today` on today; `aria-current="date"` on the selected day; `dayAttrs` | |
| Day, unavailable, link mode | `<td><span class="fc-calendar-day" aria-disabled="true">` | `fc-calendar-today` when it is today; no `aria-current` | |
| Day, form mode | `<td><label class="fc-calendar-day"><input type="radio" class="fc-calendar-radio" name value>` | on the radio: `checked` (selected), `disabled` (unavailable, or the control disabled), `required`, `dayAttrs`; `fc-calendar-today` on the label | the radio covers the cell, invisibly |
| Day number | `<span aria-hidden="true">{day}</span>` | | what is seen |
| Day name | `<span class="fc-sr-only">` | the full date and what applies to it, see below | what is read |
| Mark | `<span class="fc-calendar-mark" aria-hidden="true"></span>` | last in the day, only on a marked day | a dot; its meaning is in the day's name |

**The day's name** is `{weekday} {day} {month} {year}` (catalog `kit.calendar.day`), followed, each after a comma and a space, by: `Today` (`kit.calendar.today`) on today; the mark's label on a marked day; `Not available` (`kit.calendar.unavailable`) on an unavailable day in link mode (in form mode the disabled radio says it).

## Props

Language-neutral parameters (see `_conventions.md`, Props). Fixtures, from the ui-kit root: `fixtures/calendar`.

| Prop | Type | Default | Notes |
|---|---|---|---|
| `id` | string | - | required; validated |
| `month` | string | - | required; `YYYY-MM`, year 0001 to 9999; anything else is refused |
| `selected` | string | - | `YYYY-MM-DD`: the chosen day |
| `today` | string | - | `YYYY-MM-DD`: today for the viewer; the kit reads no clock |
| `min`, `max` | string | - | `YYYY-MM-DD`: days before `min` or after `max` are unavailable |
| `disabledDates` | list<string> | [] | `YYYY-MM-DD`: further unavailable days |
| `marks` | list<{date, label}> | [] | days with a dot; `label` is read with the day ("3 deliveries") |
| `weekStart` | enum(monday\|sunday\|saturday) | monday | the first column; an unknown value is refused |
| `name` | string | - | selects **form mode**: the days are radios of this name whose value is the date |
| `href` | function(date) -> URL | - | link mode: the address of a day, from its `YYYY-MM-DD`. **In a fixture** it is a string in which `{date}` stands for the date |
| `prevHref`, `nextHref` | string | - | the same page for the month before and after; absent renders the button disabled (the first or last month the application offers) |
| `navAttrs` | attrs | - | on both month links (a live calendar: `{"data-on:click__prevent": "@get(el.href)"}`) |
| `dayAttrs` | attrs | - | link mode: on every day link; form mode: on every radio |
| `required` | boolean | false | form mode: `required` on every radio |
| `disabled` | boolean | false | form mode: every radio disabled |
| `class` | string | - | on the root |

`selected`, `today`, `min`, `max`, the disabled dates and the marks are compared with each day's date as text and are not otherwise checked: a value that is not a date of this month matches no day. Only `month` decides what is drawn, so only `month` is refused when malformed; each implementation offers a check of a month string for handlers that take it from a request.

## Accessibility

- A group named by its caption. The grid is a real table: the weekday headers are column headers with the full name in `abbr`.
- Each day's accessible name is the full date in words, with "Today", the mark's label and "Not available" as text. The number alone is hidden from a screen reader.
- Link mode: the days are links in the Tab order; the selected day has `aria-current="date"`. There is no arrow-key grid navigation.
- Form mode: the days are one native radio group, so Tab enters it at the checked day (the first day when none is checked), the arrow keys move and choose, and unavailable days are skipped by the browser. The focused day shows a focus ring.
- The month links are named `Previous month` and `Next month`.

## Behaviour

**(a)** Everything works as links and a form: a month link loads the page for that month; a day link loads that day; in form mode the form posts the checked date.

**(c) A live calendar.** Put the request on the month links with `navAttrs` (`{"data-on:click__prevent": "@get(el.href)"}`): the server answers with the calendar for the month the link names, which morphs into place by its `id`; `aria-live` on the caption announces the new month. In form mode this keeps the rest of the form as it is. A day link can be fetched the same way through `dayAttrs`.

## Notes for a template author

- Weekday and month names are catalog messages (`kit.calendar.month.*`, twelve; `kit.calendar.weekday.*` and `kit.calendar.weekday_short.*`, seven each), so they follow the language of the page. A language without them falls back to English.
- The dates in `value` and in the URLs are ISO text in the proleptic Gregorian calendar; `month` decides the first weekday and the number of days.
- "Today" depends on the viewer's time zone: the page decides it and passes `today`.
- `href` returns a URL that passes the URL check, built with the caller's own query escaping.
- Not built: a range of days, more than one month, week numbers, days of the neighbouring months.
