# Releasing

Container images are built and published by
[`.github/workflows/release.yml`](.github/workflows/release.yml) to
`ghcr.io/nudgebee/application-profiler-{jvm,bpf,perf,python,ruby}`, for
`linux/amd64` and `linux/arm64`.

## When images are published

- **Every push to `main`** publishes the `latest` tag and a short-SHA tag for all
  five images.
- **Pushing a `vX.Y.Z` tag** additionally publishes `X.Y.Z`, `X.Y`, and a
  short-SHA tag.
- The workflow can also be started manually via **workflow_dispatch**.

## Versioning

The project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html):

- **MAJOR** — an incompatible change to the agent's stdout JSON envelope or CLI.
- **MINOR** — a base-image change, a new capability, or a behavior change.
- **PATCH** — fixes and dependency bumps only.

## Cutting a release

1. Make sure `main` is green, **including the `Build and Publish Images` run on the
   exact commit you will tag** — a tag build uses the same tree, so if that run is
   red the tagged images will be too.
2. In [`CHANGELOG.md`](CHANGELOG.md), move the `## [Unreleased]` entries under a new
   `## [X.Y.Z] - <date>` heading and update the compare links at the bottom.
3. Tag the release commit and push the tag (this triggers the image build):

   ```bash
   git tag -a vX.Y.Z <commit> -m vX.Y.Z
   git push origin vX.Y.Z
   ```

4. Create the GitHub Release from that tag, using the changelog section as the body:

   ```bash
   gh release create vX.Y.Z --title vX.Y.Z --notes-file <notes-file> --verify-tag --latest
   ```

5. Verify every image has the new multi-arch tags:

   ```bash
   for i in jvm bpf perf python ruby; do
     docker buildx imagetools inspect ghcr.io/nudgebee/application-profiler-$i:X.Y.Z
   done
   ```

## Who can cut a release

Tag pushes and GitHub Release creation require a maintainer with push access to the
repository. Automated and CI sessions (including Claude Code cloud sessions) cannot
push tags or create releases, so steps 3 and 4 above (the tag push and release
creation) are always done by a maintainer.
