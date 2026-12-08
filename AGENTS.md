# unifi-gnmi

One gateway serves one UniFi controller through its internal Network API. The default target is the controller and its sites. Each adopted switch or AP is a target named by its MAC. Hand-written, stable YANG models describe the targets; per-version mappings translate to the internal API. Controller IDs are opaque strings: never parse or validate them.

## Working boundaries

- Support every UniFi Network release from 9.0 through the newest release. Keep model changes additive; adapt `mapping/` to the controller version. No compatibility shims for this project's older builds.
- Look in `gnxi-kit` first for schema, tree, gNMI, routing and auth logic. The kit knows no device. `models/` defines configuration, `state/` defines and reads operational data, and `unifiapi/` owns the internal HTTP API. Preserve unmodelled fields on writes.

- Never commit a Ubiquiti-owned file or put one in a public cache. Packages, jars, binaries and extracted `api/fields` JSON stay local; only release URLs, versions and SHA-256 hashes belong in the manifest. Actions consuming those files must not use remote execution or public caches.
- No test or agent contacts a live controller. Use synthetic packages for extractor tests. Sanitize controller fixtures as in `captures/`: consistently replace identifying names, addresses, MACs and serials, redact secrets and preserve references.
- Do not add documentation or extend the README unless asked. Keep design specs, plans and task files out of the repository. Never commit `.superpowers/`. Record accepted limits and deferred problems in `KNOWN_ISSUES.md`; remove entries when fixed.

## Go

- Write terse, present-tense comments about algorithms and constraints, not development history or what a function name already says. Give the Network version for measured behaviour.
- Wrap errors with context and `%w`, return them, and handle each once. Use `log/slog` through the supplied logger, not the global logger. Return gRPC statuses at service boundaries.
- Pass `context.Context` first. Every goroutine has an owner that stops it. A `main` parses flags and calls into a package.
- Export only what another package uses. Define a fact once. Share helpers rather than copying from siblings. Split files that mix concerns or pass roughly 500 lines.
- Equivalent cases behave the same; comment on why when they must differ. Use table-driven tests for cases of the same shape, shared helpers in test packages, and no mutable package variables as test hooks.

## Checks before you call it done

- Run `gofmt -l .`, `bazel run //tools/lint`, `go test ./...` and `bazel test //...`. Fix lint findings; a `//nolint` needs its reason on the same line. Keep the Bazel CPU and job limits on this shared machine.
- After package or import changes run `bazel run //:gazelle` and commit the BUILD changes.
- After schema or generator changes run `go generate ./models ./state` and commit the generated config and oper YANG under `yang/`. The schema tests also run `yanglint` when installed.
- To take on a Network release, update `specs/releases.json` with `bazel run //specs:update`. Include the release in the spec matrix for its minor and run `bazel test //mapping:specs_test` explicitly (it is not part of `//...`). Extend the mapping and its version selection for the release, then rerun the matrix and ordinary tests. Do not refresh the manifest for unrelated changes.
