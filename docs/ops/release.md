# Releases

How a version of gotwamp is released, what the workflow produces, and how to verify it. The reasons are in
[ADR 0017](../adr/0017-release-and-image-publication.md).

## What a tag produces

Pushing a `v*` tag runs `.github/workflows/release.yml`:

| Job | Result |
|-----|--------|
| `ci-passed` | Fails unless `ci.yml` has passed on the tagged commit. The other jobs start only after it |
| `artifacts` | goreleaser (`.goreleaser.yaml`) builds the files below and uploads them to a **draft** GitHub release. It checks all six files against the manifest, checks the contents of both archives and runs the amd64 quick start before signing `checksums.txt` and adding the signature to the draft |
| `image` | Builds the image from `deploy/docker/Dockerfile`, checks its version, runs `selftest` and measures through the daemon on loopback, pushes `ghcr.io/akkanbe/gotwamp` for amd64 and arm64, and signs it |
| `publish` | Publishes the draft |

For the tag `v0.9.0-rc.1`:

- `gotwamp_0.9.0-rc.1_linux_{amd64,arm64}.tar.gz`: both binaries, LICENSE, THIRD_PARTY_LICENSES, README, CHANGELOG, `deploy/demo.sh`, the systemd unit and the example configuration
- `gotwamp_0.9.0-rc.1_{amd64,arm64}.deb`, `gotwamp-0.9.0-rc.1-1.{x86_64,aarch64}.rpm`
- `checksums.txt` (SHA-256), and its signature `checksums.txt.sigstore.json`
- `ghcr.io/akkanbe/gotwamp:0.9.0-rc.1`, signed in the registry

A tag with a pre-release part (`-rc.1`) becomes a GitHub pre-release and does not move the image tag `latest`. Any other tag does.

The notes of the release are its section of `CHANGELOG.md`; a release candidate takes the entries under "Unreleased" while that section does not exist (`.github/scripts/release-notes.sh`).

## Cutting a release

Before the first tag, [check the repository settings](#settings-of-the-repository), including private vulnerability reporting and protection of `v*` tags. Start with a release candidate, then tag the release itself.

1. For a release (not for a release candidate), move the "Unreleased" entries of `CHANGELOG.md` to a section `[0.9.0]` with the date, and merge that first. Without the section the workflow stops before it builds.
2. Wait until `ci.yml` has passed on the commit of `main` to release. CI runs the same archive and image checks as the release, and installs the deb and the rpm under systemd. The release workflow [refuses a commit](#when-ci-has-not-passed) on which CI has not passed.
3. Tag and push:

   ```sh
   git switch main && git pull --ff-only
   git tag -a v0.9.0-rc.1 -m "gotwamp v0.9.0-rc.1"
   git push origin v0.9.0-rc.1
   ```

4. Follow the run with `gh run watch` or on the Actions page.
5. **First release only**: a new package on ghcr.io is private. Make it public under the package's settings (GitHub profile → Packages → gotwamp → Package settings → Change visibility). Until then `docker pull` needs a login.
6. Verify the release (next section).

If a run fails, nothing is announced: the release is still a draft. For a transient failure, rerun the failed jobs; the draft is replaced. For a fault in the code, fix it and tag the next release candidate. Do not move a tag that was published: the Go module proxy keeps the first commit it saw for a version.

### When CI has not passed

The job `ci-passed` asks the GitHub API for the runs of `ci.yml` on the tagged commit (`.github/scripts/ci-passed.sh`). The latest run that has ended must have succeeded. Nothing is built or published otherwise, and the error says which case it is:

- **CI never ran there**: the commit was not the last one of a push to `main`, or is not on `main`. Tag a commit that CI ran on. Runs of a pull request do not count, because they test the merge with `main` and not the commit. For a commit of another branch, first run CI on that branch by hand: `gh workflow run ci.yml --ref BRANCH`.
- **CI is still running**: wait until it has passed, then rerun the failed job of the release (`gh run rerun RUN_ID --failed`). The tag stays.
- **CI failed**, also in a nightly run after the one of the push, for example on a newly published vulnerability: rerun CI if the failure was transient, and then the release. Otherwise fix it on `main` and tag the next release candidate.

## Verifying a release

The signatures are made with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) without a stored key (Sigstore keyless signing). The certificate names the workflow and the tag that signed, so a verification must state both, as below. Use cosign v3: the release is signed with v3, and older versions may not read its signature formats.

```sh
TAG=v0.9.0-rc.1
IDENTITY="https://github.com/Akkanbe/gotwamp/.github/workflows/release.yml@refs/tags/$TAG"
ISSUER=https://token.actions.githubusercontent.com

gh release download "$TAG" --repo Akkanbe/gotwamp --dir "gotwamp-$TAG"
cd "gotwamp-$TAG"
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"
sha256sum -c checksums.txt     # with only some of the files: --ignore-missing

tar -xzf "gotwamp_${TAG#v}_linux_amd64.tar.gz"
./gotwampd --version      # gotwampd v0.9.0-rc.1 (commit <short hash of the tag>, go1.27.5)
./gotwamp version
./gotwamp selftest

cosign verify "ghcr.io/akkanbe/gotwamp:${TAG#v}" \
  --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"
docker run --rm "ghcr.io/akkanbe/gotwamp:${TAG#v}" --version
docker buildx imagetools inspect "ghcr.io/akkanbe/gotwamp:${TAG#v}"   # linux/amd64 and linux/arm64
```

The commit must be that of the tag: `git rev-parse --short "$TAG^{commit}"`.

- The signature of `checksums.txt` covers every file it lists: the tar.gz, deb and rpm. The packages themselves carry no GPG signature, so verify the checksums before installing one; `apt` and `dnf` do not.
- The signature of the image is on its digest, for both architectures. To run exactly what was verified, use the digest `cosign verify` prints (`ghcr.io/akkanbe/gotwamp@sha256:...`).
- For the image tag `latest`, whose release tag is not known in advance, replace `--certificate-identity` with `--certificate-identity-regexp '^https://github\.com/Akkanbe/gotwamp/\.github/workflows/release\.yml@refs/tags/v'`.

On a host with systemd, install the package and check the service:

```sh
sudo apt-get install "./gotwamp_${TAG#v}_amd64.deb"     # or: sudo dnf install ./gotwamp-*.x86_64.rpm
sudo systemctl enable --now gotwampd
sudo -g gotwamp gotwamp status
journalctl -u gotwampd                                  # no "cannot read the clock state"
```

## Settings of the repository

The workflows cannot make these three settings; an owner of the repository does, once, before the first tag.

**Private vulnerability reporting.** [SECURITY.md](../../SECURITY.md) and the issue forms send a reporter to it, and it is
off in a new repository: *Settings → Advanced Security → Private vulnerability reporting → Enable*, or
`gh api -X PUT repos/Akkanbe/gotwamp/private-vulnerability-reporting`. Check with
`gh api repos/Akkanbe/gotwamp/private-vulnerability-reporting`, which has to answer `{"enabled":true}`.

**Who may create a release tag.** A `v*` tag starts the release, so a ruleset restricts the tags to the owners:
*Settings → Rules → Rulesets → New ruleset → New tag ruleset*, enforcement *Active*, target `v*`
(`refs/tags/v*`), the rules *Restrict creations*, *Restrict updates* and *Restrict deletions*, and the role
*Repository admin* in the bypass list. The same with the API:

```sh
gh api -X POST repos/Akkanbe/gotwamp/rulesets --input - <<'JSON'
{
  "name": "release tags",
  "target": "tag",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["refs/tags/v*"], "exclude": []}},
  "bypass_actors": [{"actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always"}],
  "rules": [{"type": "creation"}, {"type": "update"}, {"type": "deletion"}]
}
JSON
```

`actor_id` 5 is the role of a repository admin. Afterwards only an admin can push, move or delete a `v*` tag;
`release.yml` creates none, it publishes the release of a tag that exists. Check with
`gh api repos/Akkanbe/gotwamp/rulesets`.

**Actions pinned by commit.** `make lint` refuses a workflow of this repository that names an action by a tag
(`.github/scripts/actions-pinned.sh`). GitHub can refuse to run one as well, whatever branch it comes from:
*Settings → Actions → General*, the policy that requires actions to be pinned to a full-length commit SHA. Every
action of the workflows meets it.

What the workflows do themselves: every checkout sets `persist-credentials: false`
(`.github/scripts/checkout-credentials.sh`, part of `make lint`), each job names the permissions of its token, and a
release needs a passed run of `ci.yml` on the tagged commit.

## Testing the build without a tag

`make release-snapshot` builds the same files into `dist/` without signing or publishing (cosign is not needed), as version `0.0.1-next` while the repository has no tag. It needs [goreleaser](https://goreleaser.com/install/); the workflows pin the version they use. `goreleaser check` validates the configuration. `make docker` builds the image for the local architecture.

On Linux amd64, run the same checks as CI from the repository root. The archive check needs Bash and jq.
It compares the packaged files with the checkout, checks the commit reported by both programs and runs
`selftest` and the demo. The image check runs with only the loopback interface.

```sh
make release-snapshot
.github/scripts/verify-artifacts.sh
make docker IMAGE=gotwamp:verify VERSION=dev
.github/scripts/verify-image.sh dev
```
