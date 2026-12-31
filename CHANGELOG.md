# Changelog

All notable changes to the NudgeBee application profiler images are recorded here.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
the project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Images are published to
`ghcr.io/nudgebee/application-profiler-{jvm,bpf,perf,python,ruby}`
for `linux/amd64` and `linux/arm64`. See [RELEASING.md](RELEASING.md) for how a
release is cut.

## [Unreleased]

### Fixed
- **ruby:** rbspy 0.57.0 (was 0.27.0) so CPU profiles work on Ruby 3.1.7,
  3.2.7 to 3.2.11, 3.3.7 to 3.3.14, 3.4, 4.0 and 4.1.0. The old rbspy refused
  them. (#195)

## [0.2.0] - 2026-12-29

Second feature release since 0.1.2. Every image now runs on Red Hat UBI 9, arm64
images are published again, and the privileged agent is hardened against a
profiled container tampering with staging.

### Security
- **jvm:** confine async-profiler/jcmd staging to the target's own filesystem
  (CWE-59) — the agent no longer follows a symlink a profiled container plants
  when staging or reading files, so the target cannot make root read or write
  arbitrary files in the agent or host. Scripts run from the image rather than
  the target's `/tmp`, FIFOs/non-regular files are rejected, and heap dumps
  stream straight into gzip with bounded result sizes. (#193, #129)

### Added
- Red Hat UBI 9 base image for all profiler images. (#188)
- `perf` and `ruby` `linux/arm64` images build and publish again. (#192)

### Fixed
- Java and Node profiling on pods with `readOnlyRootFilesystem: true` or a volume
  mounted over `/tmp`, by reaching the target through its own mount namespace. (#129)
- **python:** py-spy 0.4.4 so CPU profiles work on CPython 3.14.5+ (#191); the
  target is no longer left stopped after a CPU profile (#190); austin-python
  2.6.0 (#157).
- **go:** discover the pprof port across all of a process's listeners, loopback
  first. (#165)

### Dependencies
- 21 dependency and CI updates, including `golang.org/x/text` 0.42.0 (#156),
  grouped Go module bumps, Alpine / Golang / Rust builder images, and
  `actions/checkout` + `actions/setup-go` v7.

## [0.1.2] - 2026-10-29
- Rebuild images on patched OS packages and Go 1.26.10.

## [0.1.1] - 2026-07-10
- Security: bump the bpf builder to Go 1.26.4 and upgrade the Alpine base.

## [0.1.0] - 2026-05-13
- Initial release.

[Unreleased]: https://github.com/nudgebee/application-profiler/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/nudgebee/application-profiler/compare/v0.1.2...v0.2.0
[0.1.2]: https://github.com/nudgebee/application-profiler/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/nudgebee/application-profiler/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/nudgebee/application-profiler/releases/tag/v0.1.0
