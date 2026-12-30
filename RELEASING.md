# Releasing

Wait until the `test` workflow has passed for the commit on `main`, then tag it and push the
tag:

```sh
git tag v1.2.3 && git push origin v1.2.3
```

The `release` workflow checks that those tests passed, builds for macOS and Linux, signs a
[build attestation](https://docs.github.com/en/actions/concepts/security/artifact-attestations),
publishes the release and adds it to
[billysbar/homebrew-tap](https://github.com/billysbar/homebrew-tap). If a step fails before
publishing, the release stays a draft. A tag like `v1.2.3-rc.1` makes a pre-release, which
Homebrew does not get.

It needs the repository to be public, and a `HOMEBREW_TAP_GITHUB_TOKEN` secret: a
fine-grained token with *Contents: Read and write* on the tap only. If the token has
expired, replace it and re-run the `homebrew` job.
