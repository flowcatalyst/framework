// Package flags is the framework's feature-flag capability (flags contract, docs/contracts/flags.md):
// code-declared boolean and closed-enum flags evaluated strictly in memory against an immutable
// snapshot, backed by pluggable drivers (memory, database, redis, or FlowCatalyst platform).
package flags
