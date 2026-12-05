---
name: flowcatalyst-admin-pages
description: Use when a server-rendered application built on the FlowCatalyst framework (templ in Go, JTE in Java) needs its admin area, which means mounting the framework's admin pages (about, configuration, event types, roles, users and invitations, activity, Java's platform config), adding the application's own admin section in the admin shell, or replacing one standard page.
---

# The admin area of a server-rendered service

The framework draws the admin area for you: the application's own app shell with its navigation
replaced by the admin sections the viewer may use, and a page for each of the framework's sections.
Each page calls its section's typed operations **in process** with the request's `Context`, so the
operations' permission checks, validation, platform confinement and error mapping all still apply.
You write only your own sections' pages.

Full page: <https://docs.flowcatalyst.tech/framework/ui/server-rendered/>.
The admin registry and its permissions: <https://docs.flowcatalyst.tech/framework/web/admin/>.

## Before you start

1. The application has the server-rendered UI and its shell (Go `fwui` with `views.WithShell`, Java
   `Views.builder(assets).shell(...)`); the pages edit that shell's navigation for admin pages only.
2. The admin sections are registered: Go `admin.Declare(web, code)` with `adm.Config()` and the
   platform's sections; Java `Admin.declare(app, code).config()` and `PlatformAdmin`'s sections.
   A page is mounted only for a standard section the registry has.
3. Requests resolve a `Context` (the auth module). Every admin route requires one.

## Mounting the pages

Go, from `go/ui/fwui/examples/orders-demo-templ/main.go`:

```go
adminPages, err := adminui.New(mod, adm, adminui.BackTo("/orders"))
if err != nil {
	return nil, err
}
srv, err := httpfw.NewServer(b, web,
	[]*httpfw.Routes{mod.Routes(), pages, admRoutes, adminPages.Routes(), adminRoutes(adminPages, store)},
	httpfw.WithResolver(demoAdministrator{}))
```

Java, from `OrdersJteDemo` in `examples/orders-demo-jte`:

```java
AdminRegistry registry = admin.mount(b, routes);
AdminPages pages = AdminPages.builder(views, registry).backTo("/orders").build();
Routes adminRoutes = routes.forModule("orders-admin");
pages.routes(adminRoutes);
```

Give the pages' routes to the **same server** as the admin operations' routes: a page calls them in
process, and start-up refuses an operation that is declared but not bound.

| Option | Go | Java |
|---|---|---|
| The "Back to the application" link (a local path) | `adminui.BackTo(path)` | `.backTo(path)` |
| Rows per list page (1 to 200, default 25) | `adminui.PageSize(n)` | `.pageSize(n)` |
| Serve a standard page yourself | `adminui.Without(adminui.Roles)` | `.without(AdminPages.ROLES)` |

## Your own section

Register it in the admin registry, then draw its page in the admin shell. The page refuses a viewer
who may not use the section (its permission; a platform operator for an operators-only section).

```go
var ordersAdmin = admin.NewSection("orders", "Orders", admin.PathPrefix+"/orders", application+":admin:orders:view").
	WithIcon("i-lucide-list").WithDescription("How many orders the demo holds, by status.")

rt.HandleContext("GET "+ordersAdmin.Path, func(w http.ResponseWriter, r *http.Request, cx fw.Context) error {
	return pages.Page(w, r, cx, ordersAdmin.ID, "Orders", orderCounts(store))
})
```

```java
routes.get(SECTION.path(), r -> pages.page(r, SECTION.id(), "Orders", counts(store)), RouteOptions.requiresContext());
```

## Rules

- Do not hand-build pages for the framework's sections; replace one only with `Without` /
  `without`. Two versions of a page drift, and only one is tested against the operations.
- Read data through the section's typed operations, never a second query or platform client: the
  operation holds the permission check and the client confinement.
- Show an action only when the viewer holds the permission of the operation it calls, and let its
  route check it again (as the framework's pages do): hiding a button is not a permission check.
- Answer a credential shown once (an invitation link, a revealed secret) with
  `Cache-Control: no-store`, and never put it in a redirect, a list or a log line: it would be
  stored or replayed.
- New words go in the `admin.` namespace, in every catalog the application ships (en and af in
  the kit): a missing key shows the key to the reader.
- Use the kit's components and its `fc-*` classes in your section's page, with no colour of your
  own, so the application's theme and a client's override style it.
- In Go the platform-config page does not exist: Go has no `platform-config` section.

## Done means

- `GET /admin` sends a viewer to the first section they may use, and each page renders as a
  document and as a Datastar patch.
- A test signs in a viewer without a section's permission and gets `403` from its page, with the
  section missing from the navigation.
- Your section is listed in the admin navigation and drawn in the admin shell.
