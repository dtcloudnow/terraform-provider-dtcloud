# Releasing

The provider is published to the Terraform Registry as
[`dtcloudnow/dtcloud`](https://registry.terraform.io/providers/dtcloudnow/dtcloud). Users install it
with `terraform init`; nobody is handed a binary.

## Versioning

`YY.MINOR.PATCH`, where the major is the DT Cloud release year: `26.0.0`, `26.0.1`. Releases within
the year count up the patch, new resources included.

The examples pin `~> 26.0.0`, so `terraform init -upgrade` takes every 26.0.x release. When a release
asks something of existing configurations, `CHANGELOG.md` says so under `NOTES`, together with what to
do when upgrading. To make a step that users take only deliberately, raise the minor and move the
examples' pin with it (`~> 26.1.0`).

Tags are `v` plus the version (`v26.0.1`). A published version is never reused: the Registry and every
user's lock file have recorded its checksums.

## Where things run

| | GitLab (development) | GitHub (public mirror of `main` and tags) |
|---|---|---|
| Every push / MR | `test`: gofmt, vet, build, offline tests | `ci.yml` on `main`: the same |
| On demand | `acceptance`: real API, then sweep | — |
| Tag `v*` | — | `release.yml`: GoReleaser, GPG signature, GitHub release |

The Registry watches the GitHub repository and picks up each new release by itself.

## Cutting a release

1. **dt-go first.** If the provider needs anything in dt-go that is not tagged yet, release dt-go
   and require that version (`go get github.com/dtcloudnow/dt-go/v26@vX && go mod tidy`).
   `go.mod` must not carry a `replace`; the release workflow refuses one.
2. On `dev`: the `test` job is green, and a recent `acceptance` run passed.
3. In `CHANGELOG.md`, drop `(Unreleased)` from the `## X` heading.
4. Merge `dev` into `main`.
5. Tag `vX` **on `main`** in GitLab (Code → Tags → New tag). The mirror pushes it to GitHub, and the
   tag starts `release.yml`.
6. Check the result: the GitHub release has the zips, `_SHA256SUMS`, `_SHA256SUMS.sig` and
   `_manifest.json`; the Registry lists the version within a few minutes; a clean directory with
   `version = "X"` runs `terraform init`.

The release workflow needs the `GPG_PRIVATE_KEY` and `PASSPHRASE` secrets in the GitHub `release`
environment. The public half of that key is registered with the Registry under the `dtcloudnow`
namespace; a new key has to be added there before it signs a release.
