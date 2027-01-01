# Security

## Security of released binaries

Binaries published in the [Releases](https://github.com/bluenviron/mediamtx/releases) section of GitHub are the output of a building process that is fully visible, prevents hidden changes or external interferences in published artifacts, and allows validation by third parties:

1. During every release, the [Release workflow](https://github.com/bluenviron/mediamtx/actions/workflows/release.yml) is triggered on GitHub.

2. The release workflow pulls the source code and builds binaries.

3. The Windows binary is signed by [SigPath](https://signpath.io/).

4. The release workflow computes SHA256 checksums of binaries and publishes them to a public blockchain (Sigstore Public Good Instance) through [GitHub Attestations](https://docs.github.com/en/actions/concepts/security/artifact-attestations).

5. Checksums and binaries are published on the Release page.

6. Binaries can be downloaded by users.

It is possible to verify that SHA256 checksums of binaries correspond to the one published on Sigstore by running:

```sh
ls mediamtx* | xargs -L1 gh attestation verify --repo bluenviron/mediamtx
```

## Reporting vulnerabilities

Check out the [Security policy](https://github.com/bluenviron/mediamtx/security) on GitHub.
