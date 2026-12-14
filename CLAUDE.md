# CLAUDE.md

See [`AGENTS.md`](AGENTS.md) for the component map, invariants, read-first list, gates, and prose
rules, and [`CONTRIBUTING.md`](CONTRIBUTING.md) for bootstrap, generated code, and database policy.

Quick reference:

- Gates: `just check` (headless), `just check-all` (adds the Postgres suites).
- Architecture is the source of truth: `docs/architecture/`, `docs/decisions/`.
- Contracts change first: `contracts/proto` then `just proto-gen`;
  `contracts/node-protocol/messages.schema.json` then the Rust and Go wire types and their
  conformance tests.
- No em-dashes in prose or comments; present tense; rationale lives in `docs/`.
