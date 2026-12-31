# AWS component (AWSKit) design

Built on [miyako/4d-component-template](https://github.com/miyako/4d-component-template).
Release and workflow rules live in `AGENTS.md`.

## Identity and packaging

| Item | Value |
| --- | --- |
| Repository / component / release ZIP | `AWS` (`miyako/AWS`, `dist/AWS.zip`) |
| 4D host namespace | `AWSKit` |
| Feature classes | `SSO`, `Cognito`, `IAM`, `S3`, `Certificate`, `CDN` |
| Internal classes | `_AWS`, `_CLI`, `_Process` |
| Bundled CLI | `Resources/bin/macOS/awskit`, `Resources/bin/Windows/awskit.exe` |
| Language | Go, AWS SDK for Go v2, `CGO_ENABLED=0` |

The CLI is a purpose-built executable for a **closed catalog** of operations.
It is not the official Python AWS CLI and it does not execute a shell. That keeps
the component self-contained, avoids a Python runtime, and keeps credentials out
of process arguments.

## Layers

```
host 4D code
  cs.AWSKit.{SSO, Cognito, IAM, S3, Certificate, CDN}   feature API
  cs._AWS                                               request, merge, decode
  cs._CLI -> cs._Process -> 4D.SystemWorker             bundled binary only
  Resources/bin/<platform>/awskit                       Go, AWS SDK v2
  AWS APIs over HTTPS (SigV4)
```

- `_CLI` resolves `/RESOURCES/bin` only. There is no PATH fallback, download or
  implicit chmod.
- `_Process` quotes literal arguments for the platform, rejects non-Text/File/
  Folder values and embedded NUL, passes parameters on **stdin**, closes stdin,
  waits with a finite timeout, and distinguishes launch failure, timeout,
  nonzero exit and malformed protocol.
- `_AWS` adds profile/region/timeout, merges optional fields without replacing
  required ones, converts 4D File/Folder values to native paths, and decodes the
  versioned JSON envelope. Response stdout is retained for the host contract;
  callers must not log response objects containing credentials or tokens.
- `_CLI`, `_Process`, `_CaptureError` contain no AWS-specific logic.

## CLI protocol

`awskit <group> <operation>` reads one JSON object from stdin and writes exactly
one JSON line:

- success: `{"protocol":1,"result":...}` on stdout, exit `0`;
- AWS/runtime error: `{"protocol":1,"error":{"code":...,"message":...}}` on
  stderr, exit `1`;
- invalid arguments: the same error envelope, exit `2`;
- `awskit --version` and `awskit ops` are the discovery probes. `ops` lists the
  closed catalog used by host contract tests.

Parameters use explicit JSON field names; unknown fields are rejected. Each
operation has a finite `timeoutSeconds` (default 25, maximum 3600). Credentials
come from the SDK default chain; pass `profile` explicitly because GUI apps and
service accounts often do not inherit a shell environment.

## Service surface

- **SSO (IAM Identity Center):** device-authorization login start/poll, token
  cache compatible with the AWS SDK, logout and STS `whoami`. The 4D class can
  poll without holding a process for the whole browser wait.
- **Cognito:** native sign-in (Authorization Code + PKCE), refresh, user-pool
  listing, app-client creation and identity-provider creation. Cognito user
  pools issue JWTs; they are distinct from IAM Identity Center sessions and from
  Cognito identity pools that exchange tokens for AWS credentials.
- **IAM:** list/create roles and put inline role policies. Deliberately no IAM
  users or long-lived access keys: SSO and identity pools are the intended
  credential model.
- **S3:** list/create buckets, list objects, upload folder/file, download and
  presign. Folder upload skips hidden files. Files stay on disk; bytes never
  travel as base64 through 4D JSON. Downloads refuse to overwrite an existing
  destination unless explicitly allowed.
- **ACM:** request, status and DNS validation via Route53. CloudFront requires
  certificates in `us-east-1`; the design keeps that regional rule explicit.
- **CloudFront:** create origin-access-control and distribution, write a merged
  bucket policy (preserving unrelated statements), inspect status, invalidate
  and point a Route53 alias at the distribution.

There is no arbitrary `call(service, operation, params)` passthrough. That would
be a credential-bearing shell equivalent. New operations are added one at a time
to the catalog and its host contract tests.

## Security rules

- Secrets belong in stdin JSON or pre-existing AWS SDK configuration, never in
  argv. The 4D side never returns raw tokens in feature values.
- No ambient credential pickup is invented by the component beyond the SDK
  default chain selected by the caller. Passing an explicit profile is the
  recommended default.
- TLS uses the platform verifier. There is no insecure-skip option.
- Error payloads name the offending field and value where privacy allows; raw
  SDK errors are not echoed as structured credential material.
- Native executables are shipped per platform and signed for release. The
  Windows executable goes through `miyako/4d-windows-signing`; the macOS
  universal binary is Developer ID signed and notarized through the template
  release pipeline. `release-policy.json` requires both for published versions.

## Deliberate limits and future work

- Calls are synchronous with a finite timeout. Very long transfers or
  deployments should be run in a 4D worker; progress events and cancellation are
  not yet implemented.
- No delete operations and no general IAM user/access-key management.
- The catalog covers the site-publishing path (S3 + ACM + CloudFront + Route53),
  not all AWS services.
- No Linux build target; macOS universal and Windows x64 are the supported 4D
  host platforms.
- Real AWS integration tests require an explicit sandbox account and are not
  part of default CI because they create billable resources.
- Adding Route53 site recipes beyond certificates/CDN aliases, Cognito identity
  pools, signed CloudFront URLs and hosted-login federation are the natural next
  increments; they should reuse `_AWS`, the closed protocol and the same host
  contract instead of adding a second execution path.
