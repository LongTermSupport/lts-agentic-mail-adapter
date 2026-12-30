# Independent review of the outbound path, at ab06c9a

A fresh read-only agent read the code; it ran nothing. There is no real `Sender` or `Verifier`
yet, so nothing on this path can send mail.

| Finding | What was done |
|---|---|
| H1: any human message naming the draft's hash counted as approval, a refusal included | Fixed: the whole text must be `approve <hash>`; the verifier reads mail-out only |
| H2: a second approval could send twice (clock drift, or while the first submission ran) | Fixed: no retry while one runs; an approval must be later than the attempt's end by more than the drift. An attempt a crash cut off ends when the ledger is next opened |
| M1: an encoded-word subject reads differently to the recipient | Fixed: refused |
| M2: crafted HTML stalls the sanitiser | Fixed |
| M3: no limit on sends without a human | Fixed: a daily limit per mailbox and one per pattern, past either of which a human approves |
| L5: a nil roster panics | Fixed: refused |
| L6: `<!-->` hid the text after it | Fixed |
| L1: `channel` is required, then ignored, and is not in the approval hash | Fixed: it must be the mailbox's configured channel, so the hash need not hold it |
| L2: a bare domain with a path passes `HasLink` | Open here: the inbound branch removes `HasLink` |
| L3: a budget snapshot with no day refunds the budget | Fixed: refused |
| L4: a wrong ledger path makes an empty ledger | Fixed: opening never creates; `ledger.Create` is the first-run step |

Test gaps named: no concurrent ledger test (added), and one "approval used twice" case that
another rule also refuses (open).

Not checked: nothing was run; `teamchat verify` and the adapter contract are outside this
repository; most tests off the send path; the sanitiser's hiding rules only lightly.
