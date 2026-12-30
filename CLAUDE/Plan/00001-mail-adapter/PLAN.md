# Plan 00001: the mail adapter

**Status**: Not Started

The plan is a draft and nothing is built.

## Scope

The adapter is a deterministic program with no model in it. It reads the team's mail account, checks
and strips each message to the short closed string the reader account posts in the team's mail-in room,
and later sends the team's outbound mail through a recipient allow-list. It is its own process, run on a
host that is not the bus host. The chat server never reads mail itself (owner's ruling Q165); the adapter
is the only thing that touches attacker input.

The contract it implements is kept in lts-agentic-teamchat's Plan 00024 (`ADAPTER-CONTRACT.md`,
`INJECTION-DEFENCE.md`): the two tiers, the reader and sender accounts, the closed inbound schema, the
outbound rules. Those documents move here as the first design documents and are kept in step; teamchat
keeps its own side (the rooms, the room seat, the delivery).

## Rules fixed by the owner

- **Untrusted input** goes through the general input-firewall pattern (Q163): sanitise, one closed schema
  checked by a strict parser (unknown keys refused, a size bound before parsing), a short closed string
  out. Raw input reaches no model but the untrusted-data proxy, which has no tool, no network and no
  credential.
- **Outbound allow-list** is wildcard-capable and supports negative patterns (Q162): an exclude that
  matches the canonical recipient, or that recipient with a plus tag stripped, refuses outright; an
  include is needed to send; the pattern file is a human's alone to change.
- **No credential in this repository**, in any commit or log; every secret is supplied at deploy time
  only, as a named environment variable or on stdin, never on a command line.
- **Do it right first time:** test first, a failing test seen before the code, no suppression directive,
  no discarded error, fail fast.

## Tasks

- [ ] ⬜ **Task 1.1**: repository setup, as lts-agentic-teamchat is set up: the hooks daemon, the go-qa-ci
  gate pinned by sha, the public-safety jobs (secret scan, the private-names denylist), hosted runners,
  signed commits, `main` protected with the same required checks and signed merge commits. Only
  configuration that holds no private names is copied. A one-package Go module that builds and passes the
  gate. The denylist's secret and the protection of `main` are the owner's to approve.
- [ ] ⬜ **Task 1.2**: the configuration and the closed-schema types: the strict parser, the size bound,
  the canonical form of an address (the contract's outbound rules), all unit tested with hostile fixtures.
- [ ] ⬜ **Task 1.3**: the inbound reader: fetch, sanitise, hand to the proxy interface (a fake first),
  check the answer, post to mail-in as the reader account; the per-inbox and total daily budgets; a
  refusal counted and logged once.
- [ ] ⬜ **Task 1.4**: the outbound sender: act only on the roster's current coordinator's request in
  mail-out, apply the recipient patterns, check a human approval, send, post the closed result.
- [ ] ⬜ **Task 1.5**: deployment: the two processes, their credentials from the environment, a run on a
  host that is not the bus host, then the go-live order of lts-agentic-teamchat's Plan 00024 (Task 1.11).

Every task is built test first, and each slice is reviewed by go-qa-ci before it lands.

## Not here

The room seat, the mail rooms and the delivery to seats live in lts-agentic-teamchat. The owner's open
items (the security review of the contract, the go-live approval) stay the owner's.

This repository follows the owner's CI decision recorded in lts-agentic-go-kit issue 2 (a docs-only
push passes at once, CI tests only what changed, the full suite runs at release points), as the three
extracted repositories do. The `PRIVATE_TERMS` secret and the protection of `main` are the owner's.
