// Package fwcli is the FlowCatalyst framework's command fw (docs/contracts/application-template.md):
//
//	fw new <directory> --module <path> --app <code> --title <name> --aggregate <singular> --plural <plural>
//	       [--subdomain <segment>] [--port <n>]
//	fw skills install | update [--dir <repository>]
//	fw version
//
// fw new writes a Go service the way the framework says a service should look: one aggregate, its
// use cases, checked SQL, a receiver on a named dispatch endpoint, server-rendered pages, the admin
// area, a small JSON API, tests and CI, with AGENTS.md and the framework's skills. The template
// (template/go-service) is a service that compiles as it stands, with literal tokens (sample-app,
// sample-item, SampleItem, ...) that fw replaces in one pass; there is no template language. fw
// writes nothing outside the directory, needs no network and no database, and runs no git command.
//
// The module needs only the standard library, so it never enters an application's module graph.
// It embeds the template and the skills of the commit it was built from (the skills are copied from
// the repository's skills/ folder by go/internal/conformance/shared-files.txt).
package fwcli
