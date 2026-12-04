# Security

Cross Copy Paste moves what people copy, so a security problem matters. Thank you
for looking.

## Report a problem

**Please don't open a public issue.** Instead, either:

- use **Security → Report a vulnerability** here on GitHub, or
- write to **support@crosscopypaste.com**, with "Security" in the subject.

Say what you found, how to reproduce it, and which version you used (it's at the
bottom of every app). Please don't test on other people's accounts, or in ways
that slow the service down for others.

## What happens next

- You get an answer within 7 days.
- If it's a real problem, you're told when the fix is out, and thanked by name if
  you'd like that.
- Please give us 90 days to fix it before you write about it.

## Which versions get fixes

The newest release of each app and of the server, and crosscopypaste.com itself.

## Check a download

Every release file, and the server's image, says which commit of this repository
GitHub built it from. With the [GitHub CLI](https://cli.github.com):

```sh
gh attestation verify CrossCopyPaste-Setup.exe --repo DenocyteLab/CrossCopyPaste
gh attestation verify oci://ghcr.io/denocytelab/crosscopypaste:latest --repo DenocyteLab/CrossCopyPaste
```

`SHA256SUMS.txt.sig` is signed with a key that isn't on GitHub. `ccopy update` checks
it by itself.

## What it protects, and what it doesn't

See **Security** in the [README](README.md#security), and how it works, with test
vectors, in [docs/protocol.md](docs/protocol.md).
