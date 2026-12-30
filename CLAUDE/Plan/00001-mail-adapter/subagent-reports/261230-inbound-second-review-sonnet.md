# Second independent review of the inbound path, at 94bff09

A fresh read-only agent read the code; it ran nothing. It found no way from mail or the model
past the answer schema, and none that puts a credential in the room or before the model.

| Finding | What was done |
|---|---|
| M1: a failing pass lost the ids of mail already passed over | Fixed: the line is written before the error is returned |
| L1: `fetch`, `serve` and `post` in practice share a user, so `fetch` can read the bus bundle | Open: the install document must say so |
| L2: some domains stayed whole in the room line | Fixed |
| L3: overlapping `fetch` runs duplicated mail | Fixed |
| L4: a longest answer within the schema could be refused for size | Fixed: the bound is raised |
| L5: a stranger's issue could take the red-main alert | Fixed: only the workflow's own issue is commented on |
| L6: `post` errors quoted the server and room | Fixed |
| L7: a spent budget was silent | Fixed: it is reported |
| Tests that would pass with a check removed | Added for the bundle size and the replaced signs. Open: the bundle owner check, which needs a second user |

Still open from the first review: a refused fetch stops every pass at that mail; the socket
directory must be private; no build attestation; unsupported charsets are passed over.

Not checked: the reader seat's permissions, deployment, the chat server's behaviour, external
workflows, `qa/`, and most tests in the other packages.
