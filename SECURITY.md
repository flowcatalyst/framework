# Security Policy

The FlowCatalyst application frameworks (Go, Java, Rust, and UI kits) are maintained by Andrew Graaff (Belac).

## Reporting a Vulnerability

Please **do not** report security vulnerabilities through public GitHub issues.

Instead, report them privately by either:

- Opening a [GitHub Security Advisory](https://github.com/flowcatalyst/framework/security/advisories/new), or
- Emailing **andrew@belac.io** with `[SECURITY]` in the subject line.

Please include the affected language/module and version (or commit), steps to reproduce, and any assessment of impact.

## Response & Disclosure

- Reports are acknowledged within **48 hours**.
- Confirmed issues are fixed on `main` and cut as a new release with a coordinated disclosure note crediting the reporter unless anonymity is requested.

## Supported Versions

Security fixes are applied to the latest released versions on `main`. While the frameworks are pre-1.0, older minor releases are not backported.

## Security Documentation

- [Platform security model](https://docs.flowcatalyst.tech/platform/security/)
- [Framework security & data protection](https://docs.flowcatalyst.tech/framework/core/data-protection/)
