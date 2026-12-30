<img src="assets/branding/agentic-favicon.svg" width="48" alt="project icon">

# lts-agentic-mail-adapter

A mail adapter for [lts-agentic-teamchat](https://github.com/LongTermSupport/lts-agentic-teamchat).
It reads a team's mailbox, checks and strips each message to a short closed string that a reader
account posts in the team's mail-in room, and later sends the team's outbound mail through a recipient
allow-list. It holds no model, and no credential is kept in this repository: every secret is supplied at
deploy time.

Status: the inbound path is built and not yet released; outbound can send nothing. Installing it:
[docs/install.md](docs/install.md). The plan is
[CLAUDE/Plan/00001-mail-adapter/PLAN.md](CLAUDE/Plan/00001-mail-adapter/PLAN.md).

CI status: the Denylist check of the public-safety workflow is red until the owner sets the
`PRIVATE_TERMS` repository secret (a run without it fails by design, and the check is not weakened);
`main` is not protected yet, which is also the owner's.

Licence: MIT.
