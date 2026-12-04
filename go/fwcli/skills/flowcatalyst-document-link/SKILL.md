---
name: flowcatalyst-document-link
description: Use when a mail (or another message) of an application built on the FlowCatalyst framework must give its reader a document without a sign-in, such as an invoice sent to a customer who has no account (Go `doclinks`, Java `framework-document-links`). Covers making the link in the use case that sends the mail, the one route and its rate limit, expiry, use limits and revocation, the client prefix and the client gate, tests with doclinkstest or DocumentLinksTesting, and what never to do (a token table of your own, a signed URL in a body, the link in a log or an event).
---

# Giving a document by a link

A **document link** is `{public-base-url}{path}/dl_<TSID>?k=<secret>`: a public id and a 256-bit
secret, stored only as its SHA-256. One route, `GET {path}/{id}`, rate limited, answers a valid
link with a `303` to an object-store read URL made for that request and valid one minute, and every
other link with one and the same `404` page. The contract is `docs/contracts/document-links.md`.

Both languages: Go package `doclinks` (test kit `doclinks/doclinkstest`), Java module
`framework-document-links` (package `io.flowcatalyst.framework.doclinks`, test kit
`DocumentLinksTesting` in the main jar). There is no docs page, as for mail: nothing is sent until
the platform sends mail.

## Before you start

1. **Choose the shape.** A reader who has an account, or a document for one person only (a medical
   record, an identity document), gets a route behind the application's sign-in: no link. A link is
   a bearer credential: whoever holds the mail holds the document until it expires, is used up or is
   revoked. Use it for documents the recipient may pass on (an invoice, a delivery note).
2. **Write the document to a key of its own, under the client's prefix** (`clients/{client}/` by
   default, `doclinks.ClientPrefix` or Java `clientPrefix(fn)` for another layout) and never
   overwrite it: the link serves
   whatever is at the key when it is opened. The client's purge prefix then deletes it too.
3. **Wire the module once.** After the database, the partitions and the object stores:

```go
dl := doclinks.Declare(app)
parts, err := partitions.Build(ctx, b, pd, dbs, partitions.WithTable(doclinks.Table()))
limit, err := ratelimit.Middleware(limiter, ratelimit.ClientAddress())
links, err := dl.Build(ctx, b, db, parts, stores, doclinks.Options{Limit: limit, Clients: registry})
handler, err := httpfw.Compile([]*httpfw.Routes{api, objectroutes.New(stores), links.Routes()})
```

```java
.module(PartitionsModule.builder().table(DocumentLinksModule.table()).build())
.module(DocumentLinksModule.builder()
    .limit(RateLimit.by(limiter, KeyResolvers.clientAddress()).build())
    .clientGate(lookup -> lookup.get(ClientRegistry.class)::onlyActive) // with the client lifecycle
    .build())                                  // the module mounts its route; get DocumentLinks with app.get
```

| Setting or code | Meaning |
|---|---|
| `document-links.public-base-url` | where readers reach the application, `https` (default `auth.public-base-url`) |
| `document-links.path` | the route's base path, default `/document-links` |
| `doclinks.Options.Limit`, Java `limit` | required; the Redis limiter with more than one replica |
| `doclinks.Options.Clients`, Java `clientGate` | the client-lifecycle registry: a held client's links get the one answer |
| `doclinks.Options.RefusalPage`, Java `refusalPage` | your page of the one answer, by language only |

## Making the link with the mail

In `Execute`, beside the mail that carries it, so the row and the `MAIL` row commit together:

```go
link, err := links.New(cx, doclinks.Document{Store: "invoices", Key: key, DownloadAs: "invoice-2026-11.pdf"},
	"invoice:"+invoice.ID, doclinks.Expires(30*24*time.Hour))
if err != nil {
	return nil, err
}
html := render(invoice, link.URL()) // the URL goes into the bodies, nowhere else
m, err := mail.New(InvoiceIssued, mail.To(mail.Addr(addr)), mail.HTML(html), mail.Reference("invoice:"+invoice.ID))
if err != nil {
	return nil, err
}
mailed, err := mails.Mail(cx, m)
if err != nil {
	return nil, err
}
return usecase.NewPlan(issued, usecase.Update(loaded, repo), link.Step(), mailed), nil
```

```java
DocumentLink link = links.create(cx, Document.of("invoices", key).downloadAs("invoice-2026-11.pdf"),
    "invoice:" + invoice.id(), LinkOptions.expiresIn(Duration.ofDays(30)));
Mail mail = Mail.builder(INVOICE_ISSUED).to(Address.of(addr)).subject("Your invoice")
    .html(render(invoice, link.url())).reference("invoice:" + invoice.id()).build();
return link.addTo(Plan.save(invoice, repo, issued)).andStep(mails.mail(cx, mail));
```

- `links.New` (Java `create`) writes nothing; `link.Step()` (Java `link.addTo(plan)`) writes the
  row in the run's transaction. A retried
  attempt makes a new link and renders the mail again: never keep a link between attempts.
- Outside a use case (a receiver that only notifies): `links.Write(ctx, tx.Conn(), link)` and
  `mails.Send(ctx, tx.Conn(), cx, m)` in one transaction (Java `links.write(tx, link)` and
  `mails.send(tx, cx, m)`). There is no way to write a link alone.
- Refusals are a `*doclinks.InvalidLinkError` (Java `InvalidDocumentLinkException`, with
  `reason()`) whose reason names the field (`KEY_OUTSIDE_CLIENT`, `CANNOT_SIGN`, `INVALID_EXPIRY`,
  ...), never its value. The platform's `Context` has no client and is refused.

| Option | Rule |
|---|---|
| `doclinks.Expires(d)`, Java `LinkOptions.expiresIn(d)` | 1 hour to 90 days, default 30 days, from the injected clock |
| `doclinks.MaxUses(n)`, Java `maxUses(n)` | 1 to 1,000, none by default; a use is a redirect answered. Mail scanners open links before the person: give a limit room (5 or more) |
| `DownloadAs` | the file name of the download; stored in plain text, so never a person's name |
| the reference | required, ids only (`invoice:inv_7`), normally the mail's `mail.Reference`: revocation finds links by it |

## Revoking

When the document is withdrawn, in that use case's plan:

```go
revoke, err := links.Revoke(cx, doclinks.ByReference("invoice:"+invoice.ID)) // or doclinks.ByID(id)
if err != nil {
	return nil, err
}
return usecase.NewPlan(cancelled, usecase.Update(loaded, repo), revoke), nil
```

```java
return links.revoke(cx, Revocation.byReference("invoice:" + invoice.id())) // or Revocation.byId(id)
    .addTo(Plan.save(invoice, repo, cancelled));
```

It reaches only the `Context`'s client's links that exist when the step runs: "revoke the old link,
send a new one" is one plan with `revoke` before the new `link.Step()` (Java
`link.addTo(revoke.addTo(plan))`). Revoking nothing is not an
error. A revoked link gets the one answer at once.

## Rules

- **Never build a token table, a token route or a redirect of your own**: the mistakes are security
  mistakes (a guessable token, one that never expires, a different answer for "unknown" and
  "expired"), and this module has none of them.
- **The URL goes into the message and nowhere else**: not a log line, a span, an event, an audit
  row, a view, a response or an error text. A link prints `[document link dl_...]` and refuses
  JSON for that reason; its id may go anywhere.
- **Never put a signed URL in a body**: it dies with the credentials that signed it. The route makes
  a fresh one per request.
- **Do not add a sweep, a timer or a `DELETE` for expired links**, and do not register the table
  with another retention: the partition manager drops the weeks after 105 days.
- **Do not change the route's answers**: one `404` for every refusal, `GET` only, no sign-in.
- **One link per mail.** To revoke one recipient's access, send each recipient a mail of its own.

## When you are done

- A use-case test reads the row with `doclinkstest.Records(ctx, db)` (store, key, reference,
  expiry, limit; there is no secret), takes the link out of the mail with
  `doclinkstest.Find(row.Item.HTML)` after `mailtest.Written`, and visits it with
  `doclinkstest.Visit(ctx, handler, url)`: a `303` whose `Location` the object routes serve.
- In Java the same with `DocumentLinksTesting.records(dataSource)`, `DocumentLinksTesting.find`
  after `WrittenMail.read`, and `DocumentLinksTesting.visit(client, url)` over a `TestClient` of
  the application's routes.
- A test moves the injected clock past the expiry (never waits) and shows `doclinkstest.Refused`
  (Java `DocumentLinksTesting.isRefused`).
- A revoking use case is tested: the old link is refused, a link made after it in the plan works.
- `partitions.WithTable(doclinks.Table())` (Java `DocumentLinksModule.table()`) is given, or the
  module refuses to start.
- The mail's bodies carry `link.URL()`; nothing else in the change does.
