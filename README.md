# AWS: AWSKit 4D component

A 4D component that exposes a focused set of AWS operations to host code. It
bundles a native Go executable (`awskit`) built on the AWS SDK for Go v2, so the
host needs no AWS CLI, Python runtime, or shell integration.

- Repository: `miyako/AWS`
- Current release: `0.1.0` (signed and notarized; see [AWS.zip](https://github.com/miyako/AWS/releases/tag/0.1.0))
- 4D namespace: `AWSKit`
- Supported hosts: macOS universal and Windows x64
- CLI: `Resources/bin/macOS/awskit`, `Resources/bin/Windows/awskit.exe`
- License: MIT (with bundled Go/AWS SDK notices under `Resources/licenses/`)

Design rationale and deliberate limits are in [DESIGN.md](DESIGN.md). Workflow
and release rules are in [AGENTS.md](AGENTS.md).

## Install

Install the component through 4D's Dependency manager using version `0.1.0`, or
copy the unpacked `AWS.4dbase` from the release ZIP into the host's
`Components/` folder. The release ZIP contains the compiled component and the
platform CLI resources; no separate CLI installation is required.

## Classes

Host code uses the namespaced classes, for example `cs.AWSKit.SSO`. Every class
takes a target (`"macOS-universal"` on macOS, `"Windows-x64"` on Windows) and an
optional object with `profile` and `region`.

| Class | Purpose |
| --- | --- |
| [SSO](component/AWS/Documentation/Classes/SSO.md) | IAM Identity Center device login, logout, and STS identity |
| [Cognito](component/AWS/Documentation/Classes/Cognito.md) | User-pool sign-in, token refresh, app clients, identity providers |
| [IAM](component/AWS/Documentation/Classes/IAM.md) | Role listing/creation and inline role policies |
| [S3](component/AWS/Documentation/Classes/S3.md) | Buckets, listing, folder upload, download, presigning |
| [Certificate](component/AWS/Documentation/Classes/Certificate.md) | ACM requests, status, and Route53 DNS validation |
| [CDN](component/AWS/Documentation/Classes/CDN.md) | CloudFront distributions, invalidation, and Route53 aliases |

Internal helpers are [_AWS](component/AWS/Documentation/Classes/SSO.md),
[_CLI](component/AWS/Documentation/Classes/_CLI.md), and
[_Process](component/AWS/Documentation/Classes/_Process.md). `_CLI` resolves the
bundled executable under `/RESOURCES/bin` and never falls back to `PATH`.

## Example: publish a static site with TLS

```4d
var $target : Text
$target:=Is Windows ? "Windows-x64" : "macOS-universal"
var $o : Object
$o:={profile: "dev"; region: "ap-northeast-1"}

var $r : Object
$r:=cs.AWSKit.SSO.new($target; $o).login()

var $s3 : cs.AWSKit.S3
$s3:=cs.AWSKit.S3.new($target; $o)
$r:=$s3.createBucket("example-site-bucket")
$r:=$s3.upload("example-site-bucket"; Folder("/RESOURCES/site"))

var $cert : cs.AWSKit.Certificate
$cert:=cs.AWSKit.Certificate.new($target; {profile: "dev"})
$r:=$cert.request("www.example.com")
var $arn : Text
$arn:=$r.value.arn
$r:=$cert.validateDNS($arn; "Z123EXAMPLE")
// poll $cert.status($arn) until value.status="ISSUED"

var $cdn : cs.AWSKit.CDN
$cdn:=cs.AWSKit.CDN.new($target; $o)
$r:=$cdn.create("example-site-bucket"; {aliases: ["www.example.com"]; certificateArn: $arn})
$r:=$cdn.pointDomain($r.value.id; "www.example.com"; "Z123EXAMPLE")
```

Check `$r.ok` after every call; it is omitted above for brevity. When a call
uses the OS browser for SSO or Cognito, use `login()`/`signIn()` from a process
that can open a browser, or use the `loginStart`/`loginPoll` pair and present the
verification URL yourself.

## CLI protocol

`awskit <group> <operation>` reads one JSON object from stdin and writes one
JSON line:

- success: `{"protocol":1,"result":...}` on stdout, exit `0`
- AWS/runtime error: `{"protocol":1,"error":{"code":...,"message":...}}` on stderr, exit `1`
- invalid arguments: the same error envelope, exit `2`
- discovery: `awskit --version` and `awskit ops`

| Invocation | stdout |
| --- | --- |
| `awskit --version` | `{"protocol":1,"version":"21.0.0"}` |

The catalog is closed: there is no arbitrary service/operation passthrough. The
component classes are the supported API. Parameters use explicit JSON fields,
unknown fields are rejected, and each operation has a finite `timeoutSeconds`
(default 25, maximum 3600).

## Credentials and security

Credentials come from the AWS SDK default chain. Pass `profile` explicitly for
GUI applications and service accounts that do not inherit a shell environment.
Tokens and secrets are sent on stdin, never in process arguments. Responses that
can contain credentials or tokens should not be logged; use `$r.value` after
checking `$r.ok`.

## Deliberate limits

- No delete operations, no IAM users or long-lived access keys.
- Calls are synchronous; run long transfers in a 4D worker.
- Not a clone of the `aws` CLI; add operations one at a time to the catalog and
  its host contract.
- CloudFront serves `index.html` at the root only, not for subfolders.

## Release versions

Release tags and component versions are identical **prefix-free** SemVer:
`0.1.0`, not `v0.1.0`. The Dependency manager consumes the tag:

```json
{"tag": "0.1.0"}
```

These are ordinary component versions, not [Follow 4D](https://blog.4d.com/follow-4d-version-a-smarter-way-to-manage-your-dependencies/)
host-aligned tags (`20.2.3` for the LTS line or `20R3.2` for R releases). Do not
use a `v` prefix or a Follow 4D tag for an ordinary component release.

## Workflow and credential setup

The canonical workflow profile is in `workflow-contract.json`. Validate it with
`scripts/workflow_contract.py` after installing the pinned parser from
`tooling/requirements-workflow.txt`:

```sh
python3 -m pip install -r tooling/requirements-workflow.txt
python3 scripts/workflow_contract.py --root .
```

Required Apple credential names for the signed pipeline are listed in
[the user-owned credential setup section](AGENTS.md#user-owned-credential-setup-and-reuse)
and can be installed with `scripts/set-release-secrets.sh`. The Windows signer is
enrolled separately in `miyako/4d-windows-signing`.

## Build and test

Requirements for local acceptance: Python 3.12+, Go 1.25+ (CI pins Go 1.26.10),
and the pinned free `tool4d`. Scripts are in `scripts/`; the canonical local flow
is documented in [AGENTS.md](AGENTS.md).

```sh
python3 scripts/ci_config.py download-tool4d --root .
python3 -m unittest discover -s tests
python3 scripts/build_cli.py --root . --target macos-arm64
python3 scripts/ci_config.py assemble --root .
python3 scripts/test_4d.py --root . --tool4d .tools/tool4d.app/Contents/MacOS/tool4d
python3 scripts/compile_component.py --root . --tool4d .tools/tool4d.app/Contents/MacOS/tool4d
python3 scripts/package_component.py --root . --repository miyako/AWS --tag 0.1.0 --unpack-test
python3 scripts/test_4d.py --root . --tool4d .tools/tool4d.app/Contents/MacOS/tool4d \
  --component build/release-test/AWS.4dbase
```

Release publication is handled by the `Build` GitHub Actions workflow. Version
`0.1.0` requires both Apple notarization and Windows Authenticode signing; the
Windows executable is signed through `miyako/4d-windows-signing`.


## Component package layout and releases

The authoritative component version is stored in the root `Info.plist` and is
synchronized with `package.json`, `template.json`, CLI metadata, documentation
and host contracts. Release archives contain `<repository>.4dbase/Contents/`
with `Contents/Info.plist` and the component resources under `Contents/`.

For tool4d 20.8 host acceptance only, `scripts/test_4d.py` stages a temporary
exact-byte runtime view with the archived `.4DZ`, `Resources`, and `Libraries`
adjacent to one another. This view is test-only and is never substituted for the
strict `Contents/`-based release ZIP.

Run **Build** on `main` with the optional semantic `mode` input (patch is the
default). One dispatch bumps and synchronizes the plist and other version
surfaces, commits the prepared source, validates that exact commit, and uses
the bumped version as the prefix-free tag. The former standalone version-bump
workflow is no longer used. Existing tags, releases and signing policy entries
are not rewritten.
