// Package concurrency is the framework's concurrency limit for HTTP routes (resilience contract
// section 2): a limiter holds a number of permits, the middleware takes one per request, queues a
// bounded number of requests first in, first out, and answers 503 OVERLOADED when the queue is
// full or a wait ends, and 429 CONCURRENCY_LIMITED when one key holds too much.
//
//	api, err := concurrency.New("api", concurrency.Policy{MaxConcurrent: 200, MaxQueued: 200, MaxWait: time.Second})
//	limit, err := concurrency.Middleware(api)
//	routes.Use(limit)
//
// The limit is per process and static. One limiter may guard many routes, which then share its
// permits. A streaming route holds its permit for the whole stream: give it its own limiter or none.
//
// Placement: as global middleware ([httpfw.Routes.Use]) the middleware runs before context
// resolution, so a per-key cap by [ratelimit.Client] or [ratelimit.Principal] needs it as route
// middleware ([httpfw.With]).
package concurrency
