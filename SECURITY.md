# Security policy

## Reporting a vulnerability

Please report a security problem privately, not in a public issue. Either:

- email <service@alsoasked.com>, or
- use GitHub's private vulnerability reporting, where the repository has it turned on (the "Report a vulnerability"
  button on the repository's Security tab).

Tell us what you found, how to reproduce it, and which version or commit it affects.

## What happens next

- We acknowledge your report within 3 working days.
- We send you our assessment within 10 working days.
- We aim to fix the problem and disclose it within 90 days of your report, and we agree the disclosure date with you.

## Supported versions

Only the latest major version gets fixes. This SDK targets the AlsoAsked API v1.1.

It supports the two newest Go releases. The `go` line in `go.mod` moves only in a minor release, once the older Go is
end of life.

## Verifying a release

Nothing is released yet. A release is its Git tag, and the Go checksum database records each version's hash.
`gh release verify vX.Y.Z -R AlsoAsked/also-asked-go` will check GitHub's immutable-release attestation of the tag
and commit.
