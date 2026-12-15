# Changelog

All notable changes to this project that its users need to know about are documented in this file. The format is based
on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Initial release.

### Fixed

- An error now records a Cloudflare JSON error body's `ray_id` as a Ray ID when no usable `CF-Ray` header is sent,
  including redirects and every attempt of a retried request. `RayIDs` lists one per attempt in order; `RayID` and
  the message use the last, and `ResponseMeta.RayID` reports the body ID on error responses. A 2xx body's `ray_id` is
  ignored, and an empty, comma-joined or non-string `ray_id` counts as absent.
