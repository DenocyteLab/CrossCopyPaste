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
gh attestation verify CrossCopyPaste-Setup-v0.5.6.exe --repo DenocyteLab/CrossCopyPaste \
  --signer-workflow DenocyteLab/CrossCopyPaste/.github/workflows/release.yml --source-ref refs/tags/v0.5.6
gh attestation verify oci://ghcr.io/denocytelab/crosscopypaste:0.5.6 --repo DenocyteLab/CrossCopyPaste \
  --signer-workflow DenocyteLab/CrossCopyPaste/.github/workflows/release.yml --source-ref refs/tags/v0.5.1
```

Use the version you downloaded in place of 0.5.6 (the installer, APK and Mac app
have it in their names). Without `--signer-workflow` and
`--source-ref`, any build of this repository would pass, not only a release.

`SHA256SUMS.txt.sig` is signed with a key that isn't on GitHub. `ccopy update` checks
it by itself. To check it yourself, with the release's `SHA256SUMS.txt` and
`SHA256SUMS.txt.sig` next to what you downloaded:

```sh
printf -- '-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEA/SOaQDVUDh3VcKMhmATF6w+JFToIblsy0Mca8txfMuk=\n-----END PUBLIC KEY-----\n' > release-key.pem
{ printf 'Cross Copy Paste release %s\n' v0.5.1; cat SHA256SUMS.txt; } > signed
base64 -d SHA256SUMS.txt.sig > sig
openssl pkeyutl -verify -rawin -pubin -inkey release-key.pem -in signed -sigfile sig
sha256sum --check --ignore-missing SHA256SUMS.txt
```

A spare key, kept offline, signs releases only if that one is ever lost or leaked. Its public key, for the first line in its place: `MCowBQYDK2VwAyEAAiZKsSnNsrkdINer2PndokDZVP//n1b3+o/qQ5IBqMU=`

## What it protects, and what it doesn't

See **Security** in the [README](README.md#security), and how it works, with test
vectors, in [docs/protocol.md](docs/protocol.md).
