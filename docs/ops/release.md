# Releases

How a version of gotwamp is released, what the workflow produces, and how to verify it. The reasons are in
[ADR 0017](../adr/0017-release-and-image-publication.md).

## What a tag produces

Pushing a `v*` tag runs `.github/workflows/release.yml`:

| Job | Result |
|-----|--------|
| `artifacts` | goreleaser (`.goreleaser.yaml`) builds the files below and uploads them to a **draft** GitHub release. The job then fails unless the amd64 binaries report the tag and the commit |
| `image` | Builds the image from `deploy/docker/Dockerfile`, checks its version and that `gotwamp status` answers in it, and pushes `ghcr.io/akkanbe/gotwamp` for amd64 and arm64 |
| `publish` | Publishes the draft |

For the tag `v0.1.0-rc.1`:

- `gotwamp_0.1.0-rc.1_linux_{amd64,arm64}.tar.gz`: both binaries, LICENSE, README, CHANGELOG, the systemd unit and the example configuration
- `gotwamp_0.1.0-rc.1_{amd64,arm64}.deb`, `gotwamp-0.1.0-rc.1-1.{x86_64,aarch64}.rpm`
- `checksums.txt` (SHA-256)
- `ghcr.io/akkanbe/gotwamp:0.1.0-rc.1`

A tag with a pre-release part (`-rc.1`) becomes a GitHub pre-release and does not move the image tag `latest`. Any other tag does.

## Cutting a release

Start with a release candidate, then tag the release itself.

1. Check that `ci.yml` passed on the commit of `main` to release. Its `package` job installs the deb under systemd, so it covers the packages too. The release workflow does not run the tests.
2. For a release (not for a release candidate), move the "Unreleased" entries of `CHANGELOG.md` to `[0.1.0]` with the date, and merge that first.
3. Tag and push:

   ```sh
   git switch main && git pull --ff-only
   git tag -a v0.1.0-rc.1 -m "gotwamp v0.1.0-rc.1"
   git push origin v0.1.0-rc.1
   ```

4. Follow the run with `gh run watch` or on the Actions page.
5. **First release only**: a new package on ghcr.io is private. Make it public under the package's settings (GitHub profile → Packages → gotwamp → Package settings → Change visibility). Until then `docker pull` needs a login.
6. Verify the release (next section).

If a run fails, nothing is announced: the release is still a draft. For a transient failure, rerun the failed jobs; the draft is replaced. For a fault in the code, fix it and tag the next release candidate. Do not move a tag that was published: the Go module proxy keeps the first commit it saw for a version.

## Verifying a release

```sh
TAG=v0.1.0-rc.1
gh release download "$TAG" --repo Akkanbe/gotwamp --dir "gotwamp-$TAG"
cd "gotwamp-$TAG"
sha256sum -c checksums.txt

tar -xzf "gotwamp_${TAG#v}_linux_amd64.tar.gz"
./gotwampd --version      # gotwampd v0.1.0-rc.1 (commit <short hash of the tag>, go1.27.5)
./gotwamp version

docker run --rm "ghcr.io/akkanbe/gotwamp:${TAG#v}" --version
docker buildx imagetools inspect "ghcr.io/akkanbe/gotwamp:${TAG#v}"   # linux/amd64 and linux/arm64
```

The commit must be that of the tag: `git rev-parse --short "$TAG^{commit}"`.

On a host with systemd, install the package and check the service:

```sh
sudo apt-get install "./gotwamp_${TAG#v}_amd64.deb"     # or: sudo dnf install ./gotwamp-*.x86_64.rpm
sudo systemctl enable --now gotwampd
sudo -g gotwamp gotwamp status
journalctl -u gotwampd                                  # no "cannot read the clock state"
```

## Testing the build without a tag

`make release-snapshot` builds the same files into `dist/` without publishing, as version `0.0.1-next` while the repository has no tag. It needs [goreleaser](https://goreleaser.com/install/); the workflows pin the version they use. `goreleaser check` validates the configuration. `make docker` builds the image for the local architecture.
