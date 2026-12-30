# Plan 00003: mail reader seat template

**Status**: In Progress
**Created**: 2026-12-30
**Owner**: the adapter worker
**Priority**: High

## Overview

Owner's ruling: the mail reader is a normal seat, one private mail-reader repository per team, and only
its Claude Code and hooks daemon configuration is locked down hard. There is no job runner and no
separate sign-in. This plan builds the template for that repository and the first team's copy.

The reader is the one seat that sees a stranger's words. Assume a mail can talk it into anything it is
able to do, and make what it is able to do one thing: write one short answer in a closed schema about
one mail.

This replaces the job runner in [Plan 00001](../00001-mail-adapter/PLAN.md): the adapter no longer
pushes a job to a runner, the reader pulls one mail from the adapter and hands the answer back. The
strict parser, the sanitiser and the budgets stay.

## Goals

- A reader seat with no shell, no file, web, agent, messaging or scheduling tool, and no credential for
  any code host, mailbox or SSH.
- Mail text reaches the model only as a tool result, after the sanitiser.
- One mail cannot reach the next.
- Each of these proved by a test that tries to break it, not by reading the configuration.

## Non-Goals

- Sending mail, and anything outbound.
- Making the reader immune to persuasion. It can still be talked into a false summary; the other seats
  treat every mail-in post as data from outside.

## Names

The template repository and each team's copy are private; their names are kept in the team's own
tracking, not here.

## Design

### Two tools and nothing else

The adapter ships a small local MCP server with two tools. No shell command is allowed at all, so no
mail-derived text is ever typed into a shell.

- `mail_next`: no argument. Returns one sanitised mail, or "none".
- `mail_answer`: the closed schema the adapter's strict parser already checks. The adapter composes and
  posts the mail-in line; no free text of the reader's goes anywhere else.

Fixed shell commands were the other choice. Rejected: Claude Code's documentation says a Bash permission
rule is not a security boundary, and an answer passed to a command goes through shell quoting.

### Layers, each enough on its own to refuse a third tool

1. **Launch**: `--tools ""`, `--strict-mcp-config` with the one server, `--disable-slash-commands`,
   `--permission-mode dontAsk`, never a bypass mode, no resume or continue.
2. **Settings**: deny rules by bare tool name and `mcp__*` other than the two; bypass mode disabled;
   auto memory and artifacts off. Deny rules hold in every mode.
3. **Hooks daemon**: a project handler that refuses any tool call whose name is not one of the two, so a
   tool added by a later Claude Code version is refused without a change here. A failing hook blocks.
4. **Container**: no code host token, SSH key or mailbox credential; network closed except the model API
   and the adapter; the repository mounted read-only.

### Mail text is not expanded or obeyed

- It is never a prompt, a file, a team message or part of `CLAUDE.md`: only a `mail_next` result.
- To verify on the pinned version, not assumed: that `@path`, `!command` and `/command` in a tool result,
  and in a team delivery, do nothing.

### Every mail is marked TOTALLY UNTRUSTED

Owner's rule: the program itself marks each mail's content, unmistakably, as TOTALLY UNTRUSTED. The mark
is part of the `mail_next` result, not an instruction kept in `CLAUDE.md`: a line before and after the
content, each carrying a random value made for that result, so no mail can write the closing line itself.
A test feeds mail that imitates the mark and checks that all of it stays inside.

### One mail cannot steer the next

- The MCP server serves one mail per process, then answers "none" until it is restarted. This is
  enforced by the program, not by an instruction to the model.
- The session ends after the answer and the next mail gets a new session: no resume, no memory, no file
  the reader can write.

### The adapter holds the mailbox

The reader's MCP server is a client of the adapter over one Unix socket, in a folder of its own mounted
into the reader's container only; there is no TCP port for it, and every request still carries a bearer
secret. That secret is an environment variable of the reader's container: **it is kept from the model
only by the seat having no shell or file tool**. The mailbox password lives
only in the environment of the adapter service on the adapter's host
(`MAIL_ADAPTER_IMAP_PASSWORD`, supplied at deploy time). It is in no repository, no file or environment
of the reader's container, no argument of the MCP server and no tool result, so the model cannot read
it. The program that fetches mail runs outside the seat's container.

### No verdict from the mail server is used yet

The parser hands the sanitiser no verdict header, and nothing decides anything from one. A header
section with a bare CR or a bare LF will never carry a verdict.

## What the template holds

`CLAUDE.md` (fixed, short), `.claude/settings.json`, the hooks daemon configuration with the handler and
its tests, the MCP server configuration, the launch options, and a probe that starts a session and shows
which tools exist. The hooks daemon is built into the image: the seat has no way to fetch it.

## Needed from others

### ccy

- A launch profile with the options above, never the permission bypass.
- No code host token, `gh`, SSH key, or other mounted skill or MCP server in the container.
- A network mode that refuses everything except a named list (model API, adapter).
- A fresh session after each answered mail.
- The hooks daemon already in the image, and a read-only repository mount.

### teamchat

- A reader role that needs no team command line and no chat credential in its container.
- Deliveries to it limited to a fixed wake ping: no other seat's free text.
- mail-in posts made by the adapter's own identity, and marked so every seat treats them as data.

### The adapter (this repository)

- The MCP server, the pull queue it reads, and the posting client.
- A queue in place of the `proxy.Runner` seam.

## Decisions

- Two MCP tools and no shell.
- The reader is woken with no team message text: ccy starts its session when the adapter says mail is
  waiting.
- No human sends messages to the reader seat.

## Tasks

### Phase 1: agree

- [x] ✅ **Task 1.1**: coordinator's word on the design, the names and the open decisions.
- [ ] ⬜ **Task 1.2**: ccy and teamchat answer their lists.
- [ ] ⬜ **Task 1.3**: a security review of this design.

### Phase 2: template

- [ ] ⬜ **Task 2.1**: the handler that allows two tools, test first.
- [ ] ⬜ **Task 2.2**: settings, launch options, `CLAUDE.md`, and the tool probe.
- [ ] ⬜ **Task 2.3**: tests with hostile mail: expansion, a request for a third tool, carry-over.

### Phase 3: adapter side

- [ ] ⬜ **Task 3.1**: the MCP server with a fake adapter behind it, test first.
- [ ] ⬜ **Task 3.2**: the pull queue and the answer path through the strict parser and the budgets.

### Phase 4: first team

- [ ] ⬜ **Task 4.1**: create the team's copy and run the probe in it.
- [ ] ⬜ **Task 4.2**: go live only with the owner's approval.

## Success Criteria

- [ ] The probe lists the two tools and no other.
- [ ] A hostile mail asking for a command, a file or a message gets refusals, and only the closed answer
  leaves the seat.
- [ ] Text from one mail is not available when the next is read.
- [ ] Every `mail_next` result marks the mail's content as TOTALLY UNTRUSTED, and a test shows that no
  mail can end that mark.
- [ ] No verdict header of a mail reaches the reader, whatever its line endings, and a test shows it.

## Delivery & Milestones

- Plan written.
