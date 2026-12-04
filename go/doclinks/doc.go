// Package doclinks is document links (docs/contracts/document-links.md): a link in a mail (or an
// SMS, or a letter) that gives its reader one object-store value without a sign-in, such as an
// invoice sent to a customer who has no account. The link is {public-base-url}{path}/dl_<TSID>?k=<secret>:
// a public id and a 256-bit secret, stored only as its SHA-256. One route, GET {path}/{id}, rate
// limited, turns a valid link into a 303 redirect to an object-store read URL made for that request
// and valid one minute, and every other link into one and the same 404 answer.
//
// A link is made in the use case that sends the message carrying it, and its row commits with
// that message or not at all:
//
//	link, err := links.New(cx, doclinks.Document{Store: "invoices", Key: key, DownloadAs: "invoice-2026-11.pdf"},
//		"invoice:"+invoice.ID, doclinks.Expires(30*24*time.Hour))
//	if err != nil {
//		return nil, err
//	}
//	html := render(invoice, link.URL()) // the URL goes into the bodies, nowhere else
//	m, err := mail.New(InvoiceIssued, mail.To(mail.Addr(addr)), mail.HTML(html), mail.Reference("invoice:"+invoice.ID))
//	...
//	mailed, err := mails.Mail(cx, m)
//	...
//	return usecase.NewPlan(issued, usecase.Update(loaded, repo), link.Step(), mailed), nil
//
// A link is a bearer credential: whoever holds the mail holds the document until the link expires
// (1 hour to 90 days, default 30 days), is used up (an optional use limit) or is revoked
// ([Links.Revoke], a plan step of the use case that withdraws the document). Use it for documents
// the recipient may pass on; a document for one person only is a route behind the application's
// sign-in. The key must lie under the client's prefix (clients/{client}/ by default). The table
// fw_document_links is partitioned by week and dropped after 105 days ([Table]); the
// client-lifecycle purge deletes a client's rows.
//
// Wiring, after the database, the partitions and the object stores:
//
//	dl := doclinks.Declare(app)
//	parts, err := partitions.Build(ctx, b, pd, dbs, partitions.WithTable(doclinks.Table()))
//	limit, err := ratelimit.Middleware(limiter, ratelimit.ClientAddress())
//	links, err := dl.Build(ctx, b, db, parts, stores, doclinks.Options{Limit: limit, Clients: registry})
//	srv, err := httpfw.NewServer(b, web, []*httpfw.Routes{api, objectroutes.New(stores), links.Routes()})
package doclinks
