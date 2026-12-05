---
name: flowcatalyst-flags-and-settings
description: Use when adding a value that changes how an application built on the FlowCatalyst framework behaves, and deciding where it belongs; the choices are a feature flag, kill switch or gradual rollout (Go `flags`, Java `framework-core` `Flags`), a per-client business setting (Go `clientsettings`, Java `framework-data` `ClientSettingsStore`), a configuration setting or an application secret (Go `config`, Java `framework-core`), or a client's credential (Go `secrets`, Java `framework-core`). Covers which one to use and the rules of each.
---

# Flags, client settings, configuration and secrets

A value that changes behaviour has exactly one right place, and the place follows from who changes
it, when, and for whom. Choose from the table before you write anything; a value in the wrong place
is hard to move once deployments or clients depend on it.

Pages: <https://docs.flowcatalyst.tech/framework/core/feature-flags/>,
<https://docs.flowcatalyst.tech/framework/core/client-settings/>,
<https://docs.flowcatalyst.tech/framework/core/config/>,
<https://docs.flowcatalyst.tech/framework/core/secrets/>.

## Which one

| The value | Belongs in | Changed |
|---|---|---|
| The same for every client, different per deployment: a URL, a pool size, a timeout, a port | configuration | at start-up, by a restart |
| A credential of the application: a database password, a client secret, a signing key | configuration, as a setting of type secret, from the environment | at start-up, never in the repository |
| A business parameter of one client: SLA minutes, a time zone, a retention period, a mapping | a client setting | while running, by a use case |
| A credential of one client's system: its SFTP password, its API key | a per-client secret; the application stores only its reference | in the secret store, by an operator |
| A capability switched at run time: a release gate, a kill switch, a gradual rollout, a pilot, or a small closed set of variants of one behaviour | a feature flag, `BOOL` or closed `ENUM` | while running, by an operator |
| Who may do something | a permission, checked in the use case's authorize phase | never a flag |

A value that is not on or off, or one of a few named variants, is not a flag. A flag that could
hold any value becomes a configuration store nobody reviews, so there are no string, number or JSON
flags, and you do not add one.

## Before you start

1. Find how the application already declares its flags, settings and configuration, and copy that.
2. Choose the default as the safe value. A flag's code default is what runs while the flag store
   cannot be reached; a client setting's default is what every client has until it sets one.
3. Choose the key and keep it. Renaming a flag key or a setting key leaves the stored values behind.

## Feature flags

| Step | Go | Java |
|---|---|---|
| declare | `flags.Bool(key, default)`, `flags.Enum(key, default, allowed...)` | `BoolFlag.of(key, default)`, `EnumFlag.ofEnum(...)`, `EnumFlag.ofStrings(...)` |
| register | `flags.Declare(app, flag.Definition(), ...)`, then `flags.Build` with `flags.WithDriver` | `Flags.declare(app).flag(...)`, then `Flags.build(boot, decl, driver)` |
| evaluate | `appFlags.Enabled(cx, flag)`, `flags.Variant(appFlags, cx, flag)` | `appFlags.enabled(ctx, flag)`, `appFlags.variant(ctx, flag)` |
| evaluate with attributes | `flags.FromContext(cx).WithAttr(k, v)`, then `EvalBool` or `flags.EvalEnum` | `EvalContext.from(ctx).withAttr(k, v)`, then `evalBool` or `evalEnum` |
| test | `flags.NewFakeFlags(defs...)`, change the fake, then `Refresh` | `FakeFlags` with `Flags.memory(fake)`, then `refresh()` |

Two flags from the framework's tests, one for operators and one a client's administrator may switch:

```go
flagSamples := flags.Bool("samples.enabled", false).
	Description("Enable sample generator").
	Lifecycle(flags.LifecyclePermanent).
	Governance(flags.GovernanceOperatorsOnly)
flagHaulLink := flags.Bool("haul-link.auto-dispatch", false).
	Governance(flags.GovernanceClientManaged)
```

- **Evaluate from the `Context` you were given**, in a request, a receiver and a loop alike. There
  is no current request to read (no thread-local, no `context.Value`), and a loop that works per
  client evaluates per client.
- **Build the `EvalContext` with what the rules need.** The short forms carry no roles and no
  attributes, and a rule on an attribute the context lacks never matches.
- **Pin a flag on a long-running aggregate.** Evaluate once when the workflow starts, store the
  value on the aggregate and read the stored value at every later step: a toggle half-way would
  otherwise plan half of a delivery one way and half the other.
- **Never bypass a permission with a flag.** Check the permission first; the flag only decides
  whether the capability is active for that client.
- **Keep governance operators-only**, the default. `CLIENT_MANAGED` is for a flag a client's own
  administrator should switch for their client. The permission `{app}:admin:flags:manage` is for
  operators: start-up and sync refuse a role that clients manage when it grants that permission,
  through a wildcard too. Give client administrators `view` and `manage-client` only.
- **Do not declare the key `tracing-capture`.** The flags module declares it
  (`flags.TracingCapture`, Java `Flags.TRACING_CAPTURE`), for operators only, and a second
  declaration is refused. Do not build another capture switch.
- **Name the driver.** The platform driver (`flowcatalyst.PlatformFlags`, Java
  `PlatformFlags.driver(fc.client())`) for a service on FlowCatalyst, else `flagsdb.Driver` or
  `flagsredis.Driver` (Java `DatabaseFlagStores.driver(db)`, `RedisFlagStores.driver(redis)`). The
  memory driver is for tests: no replica shares it and it forgets every change at restart.
- **Remove a `RELEASE` or `EXPERIMENT` flag once it is settled**, and do not remove an `ENUM`
  variant that is still stored: evaluation then falls back to the code default.

## Client settings

A setting is a constant with a key, a type, a default and a rule: Go `clientsettings.NewSetting` or
`MustSetting` with `WithRule`, Java `ClientSetting.of(key, type, default).rule(...)`. Reading is
`clientsettings.Read(ctx, store, client, setting)`, Java `store.get(client, setting)`. Writing is a
use case of your own, as in the tickets example in the framework's repository:

```go
current, err := u.Settings.ForClient(ctx, db, cx.Client())
if err != nil {
	return nil, err
}
saved, err := clientsettings.With(current.Settings(), SLA, m)
if err != nil {
	return nil, err
}
```

The plan then saves it with the event: `usecase.NewPlan(ev, u.Settings.Step(cx, current, saved))`.

- **Write a setting only through a use case**, so the change is authorized, versioned and audited.
  The framework supplies no endpoint and no page for it.
- **Check the rule in the validate phase** (`Setting.Check`, Java `setting.check(value)`), so a
  person gets a validation error with the rule's message and not a failure from `With`.
- **Never put a secret in a setting**: settings are stored as plain JSON. Store the reference.
- **Read once per request or job.** There is no cache, so every read is a query. When a later change
  must not move work in progress, record the value on your own record when the work starts.
- **A value you filter, sort or join on across clients is a column of your own table**, and a list
  that grows is an aggregate of its own: all of a client's settings are one row with one version.

## Configuration and secrets

- **Declare each setting once, in the code that reads it**: Go `config.Declare` with
  `config.String`, `config.Duration` and the others, Java `Setting.string(key)` and the others given
  to `app.module(id).declare`. Values are fixed at start-up; there is no hot reload.
- **Claim your component** (Go `Declarer.ClaimComponent`, Java `Declarer.claimComponent`), so a
  misspelt key under it fails start-up instead of being ignored.
- **No secret in the repository**: no password, token or key in code, configuration, tests or
  documents. A secret is a setting of type secret (Go `config.SecretValue`, Java `Setting.secret`)
  with no default, set by its environment variable. `config/secrets.local.yaml` is git-ignored and
  read only when `APP_ENV` is `local` or `test`.
- **Reveal a secret only where you hand it to the library that needs it**, and never log the
  revealed string. Compare a presented credential with `Matches` (Java `matches`), not with `==`.
- **Resolve a client's secret for the client of the `Context`**: Go
  `resolver.Require(ctx, cx.Client(), ref)`, Java `resolver.require(ctx.client(), ref)`. The client
  never comes from the reference, so an edited reference cannot reach another client's secret.
- **Do not write a client's credential from application code.** An operator sets it in the store.

## When you are done

- A test evaluates the flag on and off for a client with the fake, refreshing after each change.
- A long-running aggregate reads the pinned value, and a test toggles the flag half-way to show it.
- The setting's use case is tested for the change, for a value the rule refuses and for a caller
  without the permission.
- The diff holds no secret value, and a new configuration key is in the application's deployment
  notes.
