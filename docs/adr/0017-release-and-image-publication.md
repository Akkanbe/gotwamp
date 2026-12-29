# 0017. Publish releases from a tag, with the container image on GitHub Container Registry

- Status: Accepted
- Date: 2026-12-26
- Related: SPEC §9.10, PLAN §6 M6 and N1, §11 #12 and #17, [docs/ops/release.md](../ops/release.md)

## Context

The release artifacts (tar.gz, deb, rpm, checksums) had only been built as a local snapshot, whose binaries reported `commit none` (goreleaser's placeholder: the snapshot was made before the repository had a commit), and the container image only with `make docker`. No workflow ran on a tag, and no registry had been chosen for the image. v0.9.0 needs both to come from CI, reproducibly, and to identify the tag and commit they were built from.

The repository is public on GitHub, and the maintainers have no other hosting account for the project.

## Decision

- **Trigger**: pushing a `v*` tag runs `.github/workflows/release.yml`. Nothing else publishes.
- **Artifacts**: goreleaser builds tar.gz, deb, rpm and `checksums.txt` for linux amd64 / arm64 with the Go version of `go.mod`. Tags with a pre-release part (`v0.9.0-rc.1`) become GitHub pre-releases (`release.prerelease: auto`).
- **Container image**: `ghcr.io/akkanbe/gotwamp`, linux amd64 / arm64.
  - Tags: the version without `v` (`0.9.0-rc.1`), and `latest` only for versions that are not pre-releases.
  - `docker/build-push-action` builds `deploy/docker/Dockerfile`, the file `make docker` uses. It cross-compiles, so no emulation is needed.
  - OCI labels: title, description, source and licenses from the Dockerfile; version, revision and creation time from the workflow.
  - Authentication is the workflow's `GITHUB_TOKEN`; there is no stored secret.
- **Verify before publishing**: goreleaser leaves the GitHub release as a draft. The workflow checks that the amd64 binaries and the amd64 image report the tag and the commit, and that `gotwampd` in the image answers `gotwamp status`. It then pushes the image, and publishes the draft last.
- **Version string**: `v<version> (commit <short hash>, <Go version>)` in every build: `make build`, goreleaser and the image.
- **Asset names**: the `~` of a deb / rpm pre-release version is written as `-` in the file name, because GitHub renames such assets and `checksums.txt` would no longer match. The version inside the package keeps `~`, so a release candidate sorts before the release.
- **Signatures**: `checksums.txt` and the container image are signed with Sigstore cosign, keyless. The workflow's GitHub OIDC token gets a short-lived certificate that names `release.yml` and the tag; there is no key to store or rotate.
  - `checksums.txt.sigstore.json` (signature, certificate and transparency log entry in one bundle) is a release asset. It covers the tar.gz, deb and rpm through their sums.
  - The image is signed by the digest of its multi-arch index, which covers both architectures. The signature is stored next to it on ghcr.io.
  - The signing steps are in `release.yml`, after the version checks, and not in goreleaser's `signs`: goreleaser also runs those for a snapshot, and has no condition to turn them off, so `make release-snapshot` and the `package` CI job would need cosign or `--skip=sign`.
  - The workflow verifies each signature with the identity that [docs/ops/release.md](../ops/release.md) documents, before the release is published.
- Permissions are granted per job: `contents: write` to draft and publish the release, `packages: write` only to push the image, `id-token: write` only in the two jobs that sign.

## Options considered

| Option | Pros | Cons |
|--------|------|------|
| ghcr.io (chosen) | Next to the code, authenticated by the workflow token, no pull rate limit for public images | Tied to GitHub; a new package starts private and is made public once by hand |
| Docker Hub | The default registry of `docker pull` | Another account and a stored secret; pull rate limits |
| No published image (`make docker` only) | Nothing to maintain | Every user needs the sources and a build |

| Option | Pros | Cons |
|--------|------|------|
| Image by `docker/build-push-action` from the source Dockerfile (chosen) | One Dockerfile for users and releases; labels and tags by `docker/metadata-action` | The binaries are compiled twice, so those in the image are not the same files as in the packages |
| Image by goreleaser (`dockers` / `docker_manifests`) from its binaries | The same binaries everywhere | A second Dockerfile to keep in step, and per-architecture tags to join into a manifest |

| Option | Pros | Cons |
|--------|------|------|
| cosign, keyless (chosen) | No key to protect; the same tool for files and image; verified without a GitHub account | Users need cosign; signing depends on the public Sigstore services, and each signature is in a public log |
| cosign or GPG with a stored key | Works without Sigstore's services | A long-lived secret to protect, rotate and distribute the public half of |
| GitHub artifact attestations (`actions/attest-build-provenance`) | Provenance (SLSA) with `gh attestation verify` | Another action and permission. The keyless certificate already records the repository, workflow, tag and commit. Can be added later without changing the signatures |
| GPG signatures inside the deb / rpm | `rpm -K` and `dnf` can check them | A stored key; useful mostly with an apt / dnf repository, which the project does not have |

## Consequences

- A release is one `git tag` and `git push`, and a failed run leaves at most a draft release and, if only the last job failed, an image.
- `latest` (the image tag and GitHub's label) follows the most recently pushed release. Before releasing a patch for an older minor version, change the workflow so that it does not move `latest` back.
- The signatures show that a file or image came from `release.yml` on a given tag of this repository, and was not replaced afterwards. They do not protect against someone who can push a `v*` tag: restrict who may create those tags with a repository ruleset.
- The path of `release.yml` and the name of the repository are part of the identity users verify. Renaming either breaks the documented commands for later releases.
- A release fails, and stays a draft, while Sigstore is unavailable. The image is pushed before it is signed, so a failure there leaves an unsigned image (and possibly `latest`) until the job is rerun.
- The deb and rpm have no package-level GPG signature. Their users verify `checksums.txt` before installing. Revisit if the packages are ever served from an apt / dnf repository.
- Signing has not run yet: it can only be tested by pushing a tag, first a release candidate.
- Building a tag does not wait for `ci.yml`: the maintainer tags a commit whose CI passed.
