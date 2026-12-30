# Plan 00002: one mailbox login code

**Status**: Not Started
**Created**: 2026-12-30
**Owner**: dev
**Priority**: High

## Overview

An agent doing acceptance testing needs the one-time sign-in code a web service emails to a test
account. This plan builds one small command for that: it reads one mailbox and prints only the newest
code from one configured sender. It is not the mail channel of [Plan 00001](../00001-mail-adapter/PLAN.md):
no model reads mail, nothing is sent, nothing is posted to a room, and the agent never holds the
mailbox password.

## Goals

- The agent gets a fresh code by running one command and learns nothing else about the mailbox.
- The mailbox credential never reaches the machine or account the agent runs on.

## Non-Goals

- Sending mail, reading any other mailbox or sender, showing a subject, body or link.
- A network service, a daemon or a room post.

## Design

**Where it runs: on the mail server**, as its own unprivileged system user. The agent's side holds one
SSH key, limited on the server to this one command with no shell, no forwarding and no arguments taken
from the caller (a forced command that ignores `SSH_ORIGINAL_COMMAND`).

This keeps the IMAP port closed to every other machine: the command connects from the server itself.
The password is a file only the command's user can read, passed to the command on stdin, never on a
command line.

Rejected: running the command beside the agent (the password would be on the agent's machine, and the
IMAP port would have to be opened to it). Held in reserve if SSH cannot reach the server: the command
posts the code to a room, which stores the code in the room's history and needs a posting client.

**What it prints**: the code, matching a fixed digit pattern, or one fixed refusal word. All of these
must hold:

- the message carries the server's own DKIM or DMARC pass, aligned to the configured sender's domain
  (a From line alone is forgeable, and an SPF pass alone does not prove it), and only the server's own
  result header counts;
- the sender address and the subject match the configured values exactly;
- the server received it no more than the configured few minutes ago (not the message's own date);
- it is the newest such message, and no code has been released from it before. The record of
  releases keys on the message's identity, never on the code or a hash of it (a short code is found
  from its hash by trying them all).

Each release and refusal is logged with its time, never with the code or any mail text.

**Who can sign in as whom**: whoever can run the command can sign in to any account whose codes reach
this mailbox. The mailbox is for one test account with the least rights that testing needs, and is
the recovery address of nothing else.

## Where this stands

**On hold: nothing is built until the coordinator says so.** The owner is choosing between this design
and a machine credential at the web service itself, which needs no mailbox.

Checked by the server's operator:

- There is no SSH route from the agent's session to the mail server. This design needs a new
  forwarding-only entry point, which is the owner's to approve.
- The mail is read over IMAP, as the command's own user with a read-only application password, never
  from the mail store's files.

## Needed from outside this repository

- A mailbox of its own for the test account.
- On the mail server: the system user, the credential file, the restricted key and the installed binary.
- A forwarding-only SSH entry point the agent's session can reach. It does not exist yet.
- The mail server's result header, and proof that it strips a forged one from incoming mail.
- The sender's address, subject and code format, from one real message. **Not checked**; test fixtures
  are written by hand from that description, with no raw mail.

## Tasks

### Phase 1: check the ground

- [ ] 🔄 **Task 1.1**: the server's operator confirms the result header (the SSH route and the way of
  reading are answered above; the route waits on the owner)
- [ ] ⬜ **Task 1.2**: sender address, subject, code format and age limit are written into the
  configuration's description

### Phase 2: the command (test first)

- [ ] ⬜ **Task 2.1**: the selection rules above as pure code, with hostile fixtures (forged sender,
  forged result header, stale, two codes, lookalike subject)
- [ ] ⬜ **Task 2.2**: the fetch from the one mailbox, read-only, with TLS verified
- [ ] ⬜ **Task 2.3**: the command: configuration, the released-code record, the log

### Phase 3: install and prove

- [ ] ⬜ **Task 3.1**: the operator installs it behind the restricted key
- [ ] ⬜ **Task 3.2**: a live run: a requested code is returned, an old one and a forged one are refused

## Size

One small Go command, about 500 to 800 lines with its tests, one reviewed unit, plus one server-side
change by the operator. The Go module and its CI gate are on the unlanded inbound branches of
Plan 00001, so this work starts from them. An IMAP client library, if used, is a new dependency.

## Success Criteria

- [ ] The agent's session obtains a real code with one command and can obtain nothing else
- [ ] A forged, stale or repeated request is refused, shown by a test and a live run

## Delivery & Milestones

- Plan written.
