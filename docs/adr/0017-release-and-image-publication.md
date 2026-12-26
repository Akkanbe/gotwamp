# 0017. Publish releases from a tag, with the container image on GitHub Container Registry

- Status: Accepted
- Date: 2026-12-26
- Related: SPEC §9.10, PLAN §6 M6 and N1, §11 #12, [docs/ops/release.md](../ops/release.md)

## Context

The release artifacts (tar.gz, deb, rpm, checksums) had only been built as a local snapshot, whose binaries reported `commit none` (goreleaser's placeholder: the snapshot was made before the repository had a commit), and the container image only with `make docker`. No workflow ran on a tag, and no registry had been chosen for the image. v0.1.0 needs both to come from CI, reproducibly, and to identify the tag and commit they were built from.

The repository is public on GitHub, and the maintainers have no other hosting account for the project.

## Decision

- **Trigger**: pushing a `v*` tag runs `.github/workflows/release.yml`. Nothing else publishes.
- **Artifacts**: goreleaser builds tar.gz, deb, rpm and `checksums.txt` for linux amd64 / arm64 with the Go version of `go.mod`. Tags with a pre-release part (`v0.1.0-rc.1`) become GitHub pre-releases (`release.prerelease: auto`).
- **Container image**: `ghcr.io/akkanbe/gotwamp`, linux amd64 / arm64.
  - Tags: the version without `v` (`0.1.0-rc.1`), and `latest` only for versions that are not pre-releases.
  - `docker/build-push-action` builds `deploy/docker/Dockerfile`, the file `make docker` uses. It cross-compiles, so no emulation is needed.
  - OCI labels: title, description, source and licenses from the Dockerfile; version, revision and creation time from the workflow.
  - Authentication is the workflow's `GITHUB_TOKEN`; there is no stored secret.
- **Verify before publishing**: goreleaser leaves the GitHub release as a draft. The workflow checks that the amd64 binaries and the amd64 image report the tag and the commit, and that `gotwampd` in the image answers `gotwamp status`. It then pushes the image, and publishes the draft last.
- **Version string**: `v<version> (commit <short hash>, <Go version>)` in every build: `make build`, goreleaser and the image.
- **Asset names**: the `~` of a deb / rpm pre-release version is written as `-` in the file name, because GitHub renames such assets and `checksums.txt` would no longer match. The version inside the package keeps `~`, so a release candidate sorts before the release.
- Permissions are granted per job: `contents: write` to draft and publish the release, `packages: write` only to push the image.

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

## Consequences

- A release is one `git tag` and `git push`, and a failed run leaves at most a draft release and, if only the last job failed, an image.
- `latest` (the image tag and GitHub's label) follows the most recently pushed release. Before releasing a patch for an older minor version, change the workflow so that it does not move `latest` back.
- Artifacts are not signed. `checksums.txt` protects against damaged downloads, not against a compromised repository. Revisit (cosign, artifact attestations) before v1.0.
- Building a tag does not wait for `ci.yml`: the maintainer tags a commit whose CI passed.
