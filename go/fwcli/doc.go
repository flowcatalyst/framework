// Package fwcli is the FlowCatalyst framework's command fw (docs/contracts/application-template.md):
//
//	fw new <directory> [--lang go|java] --module <path>|--group <groupId> --app <code> --title <name>
//	       --aggregate <singular> --plural <plural> [--subdomain <segment>] [--port <n>]
//	fw skills install | update [--dir <repository>]
//	fw version
//
// fw new writes a Go (default) or Java 25 service the way the framework says a service should look:
// one aggregate, its use cases, checked SQL, the admin area, typed JSON operations, OpenAPI, tests
// and CI, with AGENTS.md and the framework's skills. Each template (_template/go-service and
// _template/java-service) is a service that compiles as it stands, with literal tokens (sample-app,
// sample-item, SampleItem, ...) that fw replaces in one pass; there is no template language. fw
// writes nothing outside the directory, needs no network and no database, and runs no git command.
//
// The module needs only the standard library, so it never enters an application's module graph.
// It embeds the template and the skills of the commit it was built from (the skills are copied from
// the repository's skills/ folder by go/internal/conformance/shared-files.txt).
package fwcli
