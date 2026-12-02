---
name: weft-change
description: Make a change to the greeter weft service (a new or changed RPC, handler logic, config, SQL, events, deployment) and verify it. Use for any code change in this repository.
---

# Changing greeter

1. **Contract first.** For a new or changed RPC, edit `api/greeter/v1/*.proto`:
   the `google.api.http` route and a `weft.v1.method` option (timeout,
   idempotent, `mcp: true` to expose it to agents). For data, add SQL to `db/queries/` and,
   for schema changes, a new file in `db/migrations/`.
2. **Generate.** Call the `gen` tool (or `weft gen`). Never edit `gen/` or
   `deploy/gen/`.
3. **Implement** in `internal/handler/`. Return errors as
   `weft.NewError(code, "STABLE_REASON", "message")`; take `ctx` everywhere.
4. **Test** next to the handler; run the `test` tool.
5. **Check.** Call the `check` tool until it returns `"ok": true`. For a
   finding, call `explain` with its WEFT code and fix the cause.
6. **Observe.** With the service running (`weft dev run`), call `traces`,
   `logs` and `slo_status` to confirm the change behaves as intended.
7. **Deploy** only by plan: call `deploy_plan`, show the diff and digest to
   a person, and let them run `weft deploy apply --approve <digest>`. Never
   apply yourself, and never to production.

Read `AGENTS.md` for the layout and the rules.
