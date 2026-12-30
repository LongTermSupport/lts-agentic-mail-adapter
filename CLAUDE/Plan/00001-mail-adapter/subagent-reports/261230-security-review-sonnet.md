# Security review of the inbound path

One read-only sub-agent reviewed the inbound path at `59fc7d7`: hostile mail, header rules, the
socket and token, limits, and what reaches the room line. No real mail had reached the code. It ran
nothing; the findings come from reading. Each fix has a test in the package it changes.

It found no way for the reader's token or the mailbox password to reach the model or a sender.

## Fixed

| Id | Finding | Fix |
| -- | ------- | --- |
| H1 | A body larger than its reported size broke the session, and every later mail was then passed over | `imapread` reads past it and passes over that mail only; past every bound the pass stops without advancing |
| H2 | The reader's text reached the room line able to mention, link and format | `mailin` spells those signs out; a room posts plain text |
| M1 | Crafted styles took time growing with the square of their size | `sanitise` reads comments and transform calls once |
| M2 | A large backlog overran the line bound of a search, for good | the search line has its own larger bound |
| M3 | Mail given up or passed over was not named | `serve` and `fetch` write its id, nothing of the mail |
| M4 | One line the room refused held up every later answer | the line fits one chat message; a refused one is set aside and named |
| L1 | An answer could grow past the size bound on its way to the service | `adapterclient` does not escape `<`, `>` and `&` |
| L3 | Two services starting at once could share the files | `serve` holds a lock |
| L4 | The queue ceiling allowed more than the queue file holds | the ceiling is 1,000 |

## Open

- L2: a server that refuses one fetch stops each pass at that mail. No mail is lost; passing over it
  would lose one to a passing refusal.
- L3, in part: the socket has the process's file mode for a moment before it is narrowed, so its
  directory must be private to the service. Deployment has to arrange that.
- L5: the release's checksum file sits beside the binaries, so it shows a broken download and not a
  replaced release. Build attestation is to be added with the installer.
- Mail in a character set the parser does not read is passed over, named by id only.

## Checked and found sound

TLS verifies the server's name; the mailbox is opened read-only and only peeked; no argument can
start a command; MIME depth, part and field caps hold; verdict headers are dropped, and the other
headers are not trust signals and do not reach the room line; the reader has two tools and one mail
per process, and mail cannot forge the mark around itself; the token is compared in constant time
before the body is read; configuration errors carry no values; the answer parser is strict; queue
and budget writes are atomic and a damaged file is an error.
